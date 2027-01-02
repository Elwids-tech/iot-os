import type {
  DeviceProfileParameter,
  ReportAction,
  ReportComparison,
  ReportComponent,
  ReportDefinition,
  ReportMeasure,
  ReportNote,
  ReportOf,
  ReportPage,
  ReportPeriodUnit,
  ReportScheduleDay,
  ReportTarget,
  ReportTexts,
  ReportTextsInput,
  EditableReport,
  Report,
} from "@iot-os/api-client"

/** What a report may hold; the API holds the same limits (domain/reports/limits.go). */
export const LIMITS = {
  title: 120, subtitle: 160, name: 80, message: 160, body: 1200, what: 200, who: 80, note: 80, decision: 500,
  pages: 20, figures: 4, columns: 4, series: 4, devices: 30, measures: 6, groups: 10, actions: 10, listed: 20, timedRows: 4,
}

export const reportsPath = (org: string, report?: string, edition?: string) =>
  `/organizations/${encodeURIComponent(org)}/reports${report ? `/${report}` : ""}${edition ? `/${edition}` : ""}`

/* Periods. A day is written as the API writes it, 2026-11-30, and is no moment. */

const DAY = 86_400_000
const asDate = (day: string) => new Date(`${day}T00:00:00Z`)
const asDay = (date: Date) => date.toISOString().slice(0, 10)
const words = (options: Intl.DateTimeFormatOptions) => new Intl.DateTimeFormat("en-GB", { timeZone: "UTC", ...options })
const LONG = words({ day: "numeric", month: "long", year: "numeric" })
const SHORT = words({ day: "numeric", month: "short" })
const MONTH = words({ month: "long", year: "numeric" })

export const longDay = (day: string) => LONG.format(asDate(day))
export const shortDay = (day: string) => SHORT.format(asDate(day))

export type Period = { starts_on: string; ends_on: string }

/** Chosen dates are at most this long. */
const LONGEST = 366
export const PERIODS: { value: ReportPeriodUnit; label: string; /** How many can be chosen from. */ listed: number }[] = [
  { value: "day", label: "A day", listed: 0 },
  { value: "week", label: "A week, Monday to Sunday", listed: 26 },
  { value: "month", label: "A month", listed: 24 },
  { value: "quarter", label: "A quarter", listed: 8 },
  { value: "year", label: "A year", listed: 4 },
  { value: "dates", label: "Dates you choose", listed: 0 },
]

export const daysIn = ({ starts_on, ends_on }: Period) => Math.round((asDate(ends_on).getTime() - asDate(starts_on).getTime()) / DAY) + 1

/** The day itself, or the whole week, Monday to Sunday, month, quarter or year that has it. Chosen dates are two weeks up to it. */
export function periodOf(unit: ReportPeriodUnit, day: string): Period {
  if (unit === "day") return { starts_on: day, ends_on: day }
  const at = asDate(day)
  const months = { month: 1, quarter: 3, year: 12 }[unit as string]
  if (months) {
    const first = at.getUTCMonth() - (at.getUTCMonth() % months)
    return { starts_on: asDay(new Date(Date.UTC(at.getUTCFullYear(), first, 1))), ends_on: asDay(new Date(Date.UTC(at.getUTCFullYear(), first + months, 0))) }
  }
  if (unit === "dates") return { starts_on: asDay(new Date(at.getTime() - 13 * DAY)), ends_on: day }
  const monday = at.getTime() - ((at.getUTCDay() + 6) % 7) * DAY
  return { starts_on: asDay(new Date(monday)), ends_on: asDay(new Date(monday + 6 * DAY)) }
}

/** Today in a time zone. */
export const today = (timezone?: string, now = new Date()) =>
  new Intl.DateTimeFormat("en-CA", { timeZone: timezone, year: "numeric", month: "2-digit", day: "2-digit" }).format(now)

/** The day before another one. */
export const dayBefore = (day: string) => asDay(new Date(asDate(day).getTime() - DAY))

/** The period that has the day and those before it, the latest first. */
export function periodsUntil(unit: ReportPeriodUnit, day: string, count: number): Period[] {
  const found = [periodOf(unit, day)]
  while (found.length < count) found.push(periodOf(unit, dayBefore(found[found.length - 1].starts_on)))
  return found
}

/** What is wrong with chosen dates, before they are sent. */
export function datesProblem({ starts_on, ends_on }: Period, now = today()): string | null {
  if (!starts_on || !ends_on) return "Choose both days."
  if (ends_on < starts_on) return "Choose a last day that is not before the first."
  if (starts_on > now) return "This period has not begun yet."
  return daysIn({ starts_on, ends_on }) > LONGEST ? "Choose at most a year." : null
}

export function periodLabel({ starts_on, ends_on }: Period): string {
  const [first, last] = [asDate(starts_on), asDate(ends_on)]
  if (starts_on === ends_on) return longDay(starts_on)
  const sameMonth = starts_on.slice(0, 7) === ends_on.slice(0, 7)
  if (sameMonth && first.getUTCDate() === 1 && new Date(last.getTime() + DAY).getUTCDate() === 1) return MONTH.format(first)
  const wholeMonths = first.getUTCDate() === 1 && new Date(last.getTime() + DAY).getUTCDate() === 1
  if (wholeMonths && starts_on.slice(0, 4) === ends_on.slice(0, 4))
    return first.getUTCMonth() === 0 && last.getUTCMonth() === 11 ? starts_on.slice(0, 4) : `${words({ month: "long" }).format(first)} to ${MONTH.format(last)}`
  if (sameMonth) return `${first.getUTCDate()} to ${longDay(ends_on)}`
  return starts_on.slice(0, 4) === ends_on.slice(0, 4) ? `${words({ day: "numeric", month: "long" }).format(first)} to ${longDay(ends_on)}` : `${longDay(starts_on)} to ${longDay(ends_on)}`
}

/** What the figures can stand beside. */
export function comparisons(unit: ReportPeriodUnit): { value: ReportComparison; label: string }[] {
  const what = unit === "dates" ? "dates" : unit === "day" ? "weekday" : unit
  return [
    // A Monday beside a Sunday mostly shows the weekend.
    ...(unit === "day" ? [{ value: "week_before" as const, label: "The same weekday a week earlier" }] : []),
    { value: "previous", label: unit === "dates" ? "As many days before" : `The ${unit} before` },
    // The year before is the same year.
    ...(unit === "year" ? [] : [{ value: "year_before" as const, label: `The same ${what} a year earlier` }]),
    { value: "none", label: "Nothing" },
  ]
}

/** The smallest and the largest step of a line that a period has room for. */
export const steps = (unit: ReportPeriodUnit) => ({ "1h": unit === "week" || unit === "day", "1d": unit !== "day", "1w": unit !== "week" && unit !== "day" })

/** Figures that compare or average the days of a period, which one day does not have. */
const byDay = (figure: string) => ["per_day", "highest_bucket", "lowest_bucket"].includes(figure)

/** The figures of a page of one day: a total in place of one by the day, unless it is there. */
const withoutDays = <T extends { measure: string; figure: string }>(items: T[]) =>
  items.reduce<T[]>((kept, item) => {
    if (!byDay(item.figure)) return [...kept, item]
    const total = { ...item, figure: "total" }
    return [...items, ...kept].some((one) => one.figure === "total" && one.measure === item.measure) ? kept : [...kept, total]
  }, [])

function forOneDay(page: ReportPage): ReportPage {
  if (page.component === "figures") return { ...page, items: withoutDays(page.items) }
  return page.component === "comparison" ? { ...page, columns: withoutDays(page.columns), order_by: page.columns.some((column) => byDay(column.figure)) ? null : page.order_by } : page
}

/** What each day should be is what one day should be, and comes before a total typed for a longer period. */
function targetsOfOneDay(targets: ReportTarget[]): ReportTarget[] {
  const days = targets.filter((one) => one.figure === "per_day").map((one) => ({ ...one, figure: "total", for: "day" as const }))
  const known = (target: ReportTarget) => target.figure === "total" && days.some((one) => one.measure === target.measure && one.group === target.group)
  return [...targets.filter((one) => !byDay(one.figure) && !known(one)), ...days]
}

/** The step of a line that can be read without choosing one. */
const usualStep = (unit: ReportPeriodUnit) => (unit === "year" ? "1w" : unit === "day" ? "1h" : "1d")

/** The definition for periods of another length: lines keep a step that can be read. */
export function forPeriods(definition: ReportDefinition, unit: ReportPeriodUnit): ReportDefinition {
  const known = comparisons(unit)
  const { unit: before, comparison } = definition.period
  const beside = unit === "day" && before !== "day" && comparison === "previous" ? "week_before" : comparison
  const pages = definition.pages.map((page): ReportPage => (page.component === "trend" ? { ...page, bucket: usualStep(unit) } : page))
  return {
    ...definition,
    period: { unit, comparison: known.some((one) => one.value === beside) ? beside : known[0].value },
    pages: unit === "day" ? pages.map(forOneDay) : pages,
    targets: unit === "day" ? targetsOfOneDay(definition.targets) : definition.targets,
  }
}

/** Whether a target was typed for another length of period, so that it has to be typed again. */
export const forAnother = (target: ReportTarget, unit: ReportPeriodUnit, period: Period) =>
  target.for !== unit || (unit === "dates" && target.for_days !== undefined && target.for_days !== daysIn(period))

/** A length of period after "for": `a month`, `14 days`. */
export const lengthOf = (unit: ReportPeriodUnit, days: number | undefined) => (unit !== "dates" ? `a ${unit}` : days ? `${days} ${days === 1 ? "day" : "days"}` : "the dates")

/* Readings and the figures they can give. */

export type Kind = "number" | "counter" | "state"

export function kindOf(parameter: Pick<DeviceProfileParameter, "kind" | "data_type" | "format" | "counter">): Kind | null {
  const numeric = parameter.data_type === "number" || parameter.data_type === "integer"
  if (numeric && parameter.kind === "counter") return "counter"
  if (numeric) return "number"
  return parameter.data_type === "boolean" || parameter.data_type === "enum" || (parameter.data_type === "string" && parameter.format === "hex_color") ? "state" : null
}

type NamedState = { value: string; label: string }

/** The states a profile lists: the allowed ones and the ones it names. */
export function statesOf(parameter: DeviceProfileParameter): NamedState[] {
  const named = ((parameter.display as { states?: { value: unknown; label?: string }[] } | null)?.states ?? []).filter((state) => state && typeof state === "object")
  const nameOf = (value: string) => named.find((state) => String(state.value) === value)?.label
  if (parameter.data_type === "boolean") return [{ value: "true", label: nameOf("true") ?? "On" }, { value: "false", label: nameOf("false") ?? "Off" }]
  const allowed: string[] = []
  const look = (part: unknown) => {
    if (Array.isArray(part)) part.forEach(look)
    else if (part && typeof part === "object")
      for (const [key, value] of Object.entries(part)) {
        if (key === "in" && Array.isArray(value) && Array.isArray(value[1])) allowed.push(...value[1].filter((one): one is string => typeof one === "string"))
        else look(value)
      }
  }
  look(parameter.validation)
  return [...new Set([...allowed, ...named.map((state) => String(state.value))])].map((value) => ({ value, label: nameOf(value) ?? value }))
}

const FIGURES: Record<Kind, Record<string, string>> = {
  counter: { total: "Total", per_day: "Total for each day", cost: "Cost", highest_bucket: "Highest day", lowest_bucket: "Lowest day" },
  number: {
    average: "Average", lowest: "Lowest", highest: "Highest",
    time_above: "Time above the limit", time_below: "Time below the limit", "share:time_above": "Share of the time above the limit", "share:time_below": "Share of the time below the limit",
    times_above: "Times above the limit", average_above: "Average while above the limit", average_below: "Average while below the limit",
  },
  state: { changes: "Changes" },
}

export const needsLimit = (figure: string) => /^(share:)?time_(above|below)$|^times_above$|^average_(above|below)$/.test(figure)
/** Whether the devices' figures add up to that of all of them, so that each is a part of a whole. */
export const addsUp = (figure: string) => ["total", "cost", "times_above", "changes", "time_above", "time_below"].includes(figure) || figure.startsWith("time_in:")
export const isTime = (figure: string) => figure === "time_above" || figure === "time_below" || figure.startsWith("time_in:")
const ofOneDevice = (figure: string) => figure === "average_above" || figure === "average_below"

export type FigureChoice = { value: string; label: string; disabled?: boolean }

/** What is known of a measure from its devices' profiles. */
export type MeasureFacts = { kind: Kind | null; unit: string | null; states: NamedState[] }

export function figureName(figure: string, states: NamedState[] = []): string {
  const share = figure.startsWith("share:time_in:")
  if (share || figure.startsWith("time_in:")) {
    const value = figure.slice(share ? 14 : 8)
    const state = states.find((one) => one.value === value)?.label ?? value
    return share ? `Share of the time in “${state}”` : `Time in “${state}”`
  }
  return Object.values(FIGURES).find((group) => figure in group)?.[figure] ?? figure
}

/** The figures a measure can give: one that needs a limit or a price is offered, but says so. */
export function figuresFor(measure: ReportMeasure, facts: MeasureFacts, several: boolean, unit?: ReportPeriodUnit): FigureChoice[] {
  if (!facts.kind) return []
  const plain = Object.entries(FIGURES[facts.kind])
    .filter(([value]) => (!several || !ofOneDevice(value)) && (unit !== "day" || !byDay(value)))
    .map(([value, label]) => {
      const lacks = needsLimit(value) && !measure.limit ? "set a limit first" : value === "cost" && !measure.price ? "set a price first" : null
      return { value, label: lacks ? `${label} (${lacks})` : label, disabled: lacks !== null }
    })
  const states = facts.states.flatMap((state) => [
    { value: `time_in:${state.value}`, label: figureName(`time_in:${state.value}`, facts.states) },
    { value: `share:time_in:${state.value}`, label: figureName(`share:time_in:${state.value}`, facts.states) },
  ])
  return [...states, ...plain]
}

/* The definition. */

let made = 0
/** An id no page, group or measure of the report has. */
export function freshId(prefix: string, taken: string[]): string {
  do made += 1
  while (taken.includes(`${prefix}${made}`))
  return `${prefix}${made}`
}

export const devicesOf = (definition: ReportDefinition) => [...new Set(definition.measures.flatMap((measure) => measure.readings.map((reading) => reading.device_uuid)))]

export const ofKey = (of: ReportOf | null) => (of === null ? "all" : "group" in of ? `group:${of.group}` : `device:${of.device}`)
export function ofFrom(key: string): ReportOf | null {
  if (key.startsWith("group:")) return { group: key.slice(6) }
  return key.startsWith("device:") ? { device: key.slice(7) } : null
}

/** The devices of a measure that `of` names. */
export function covered(definition: ReportDefinition, measure: ReportMeasure | undefined, of: ReportOf | null): string[] {
  const devices = measure?.readings.map((reading) => reading.device_uuid) ?? []
  if (of === null) return devices
  if ("device" in of) return devices.filter((device) => device === of.device)
  const group = definition.groups.find((one) => one.id === of.group)
  return devices.filter((device) => group?.device_uuids.includes(device))
}

export const COMPONENTS: Record<ReportComponent["component"], { name: string; about: string }> = {
  figures: { name: "Key figures", about: "Up to four numbers, each with the period before and its target." },
  comparison: { name: "Comparison", about: "Groups or devices side by side, as bars, a doughnut or a pie." },
  trend: { name: "Trend", about: "How a reading went over the period." },
  times: { name: "Time in a state", about: "How long each device ran, stood still or was over its limit." },
  alerts: { name: "Alerts", about: "How many there were, where, and the ones that matter." },
  text: { name: "Text", about: "A page of words." },
  actions: { name: "Actions and decision", about: "Who does what until when, and what you ask for." },
  about: { name: "Behind the figures", about: "How complete the readings are. Always the last page." },
}

/** The first figure a measure can give without anything being set. */
const firstFigure = (facts: MeasureFacts) =>
  facts.kind === "counter" ? "total" : facts.kind === "number" ? "average" : facts.states[0] ? `time_in:${facts.states[0].value}` : "changes"

/** A new page that can be saved as it is, or null when no measure fits it. */
export function newPage(component: Exclude<ReportComponent["component"], "about">, definition: ReportDefinition, factsOf: (measure: ReportMeasure) => MeasureFacts): ReportPage | null {
  const id = freshId("p", definition.pages.map((page) => page.id))
  const rows = definition.groups.length > 1 ? ("groups" as const) : ("devices" as const)
  const known = definition.measures.filter((measure) => factsOf(measure).kind)
  const [measure] = known
  switch (component) {
    case "text":
    case "actions":
      return { id, component }
    case "alerts":
      return { id, component, of: null, show: definition.groups.length ? "groups" : "list", most: 5 }
    case "figures":
      return measure ? { id, component, items: [{ measure: measure.id, figure: firstFigure(factsOf(measure)), of: null, label: null }] } : null
    case "comparison":
      return measure
        ? { id, component, draw: "bars", rows, columns: [{ measure: measure.id, figure: firstFigure(factsOf(measure)), label: null }], order_by: 0, combined: true, print_devices: false }
        : null
    case "trend": {
      const drawn = known.find((one) => factsOf(one).kind !== "state")
      if (!drawn) return null
      // A number has a line for each device; a counter's use adds up.
      const one = factsOf(drawn).kind === "number" && drawn.readings.length > 1 ? { device: drawn.readings[0].device_uuid } : null
      return { id, component, measure: drawn.id, series: [one], bucket: usualStep(definition.period.unit), compared: definition.period.comparison !== "none" }
    }
    case "times": {
      const timed = known.find((one) => (factsOf(one).kind === "state" && factsOf(one).states.length) || one.limit)
      if (!timed) return null
      const facts = factsOf(timed)
      return { id, component, measure: timed.id, figure: facts.kind === "state" ? firstFigure(facts) : "time_above", rows, of: null, when: false }
    }
  }
}

export function moved<T>(list: T[], from: number, to: number): T[] {
  const next = [...list]
  next.splice(to, 0, ...next.splice(from, 1))
  return next
}

/** What a page points to that is no longer there: it is changed to all devices, or goes. */
function pageFits(page: ReportPage, definition: ReportDefinition): ReportPage | null {
  const measures = new Set(definition.measures.map((measure) => measure.id))
  const stands = (of: ReportOf | null, measure: string) => of === null || covered(definition, definition.measures.find((one) => one.id === measure), of).length > 0
  const rows = definition.groups.length ? undefined : ({ rows: "devices" } as const)
  switch (page.component) {
    case "figures": {
      const items = page.items.filter((item) => measures.has(item.measure) && stands(item.of, item.measure))
      return items.length ? { ...page, items } : null
    }
    case "comparison": {
      const columns = page.columns.filter((column) => measures.has(column.measure))
      if (!columns.length) return null
      const order_by = typeof page.order_by === "number" && page.order_by >= columns.length ? 0 : page.order_by
      return { ...page, ...rows, columns, order_by }
    }
    case "trend": {
      if (!measures.has(page.measure)) return null
      const series = page.series.filter((of) => stands(of, page.measure))
      if (series.length) return { ...page, series }
      const [first] = definition.measures.find((measure) => measure.id === page.measure)!.readings
      return { ...page, series: [{ device: first.device_uuid }] }
    }
    case "times":
      return measures.has(page.measure) ? { ...page, ...rows, of: stands(page.of, page.measure) ? page.of : null } : null
    case "alerts": {
      const gone = page.of !== null && "group" in page.of && !definition.groups.some((group) => group.id === (page.of as { group: string }).group)
      return { ...page, of: gone ? null : page.of, show: definition.groups.length ? page.show : "list" }
    }
    default:
      return page
  }
}

/** The definition without what its measures and groups no longer have. */
export function fitted(definition: ReportDefinition): ReportDefinition {
  const measures = definition.measures.filter((measure) => measure.readings.length)
  const devices = new Set(measures.flatMap((measure) => measure.readings.map((reading) => reading.device_uuid)))
  const groups = definition.groups
    .map((group) => ({ ...group, device_uuids: group.device_uuids.filter((device) => devices.has(device)) }))
    .filter((group) => group.device_uuids.length)
  const next = { ...definition, measures, groups }
  next.targets = definition.targets.filter(
    (target) => measures.some((measure) => measure.id === target.measure) && (target.group === null || covered(next, measures.find((measure) => measure.id === target.measure), { group: target.group }).length > 0),
  )
  next.pages = definition.pages.flatMap((page) => pageFits(page, next) ?? [])
  return next
}

/** The pages a change takes away, to say so before it is made. */
export const pagesLost = (before: ReportDefinition, after: ReportDefinition) => before.pages.filter((page) => !after.pages.some((one) => one.id === page.id))

/** Texts as they are sent: the words, and only for pages the report has. */
export function textsToSend(texts: ReportTexts, definition: ReportDefinition): ReportTextsInput {
  const sent: ReportTextsInput = {}
  for (const page of definition.pages) {
    const one = texts[page.id]
    if (!one || page.component === "about") continue
    const said = (text: { text: string } | null) => (text?.text.trim() ? { text: text.text } : null)
    sent[page.id] = {
      message: said(one.message),
      body: said(one.body),
      ...(page.component === "actions" ? { actions: one.actions?.filter((action) => action.what.trim()), ...(one.decision?.trim() ? { decision: one.decision, decision_by: one.decision_by } : {}) } : {}),
      ...(page.component === "trend" && one.marked_day ? { marked_day: one.marked_day } : {}),
      ...(page.component === "alerts" && one.listed?.length ? { listed: one.listed } : {}),
    }
  }
  return sent
}

/** The questions an AI left in a text for its author, `[[Why did it fall?]]`. */
export const questionsIn = (text: string) => [...new Set([...text.matchAll(/\[\[(.+?)\]\]/gs)].map((found) => found[1].trim()))]

/** How many limits, prices and targets an AI set that nobody has confirmed. */
export const unconfirmed = (definition: ReportDefinition) =>
  definition.measures.filter((measure) => measure.limit && measure.limit.set_by !== "person").length +
  definition.measures.filter((measure) => measure.price?.set_by).length +
  definition.targets.filter((target) => target.set_by).length

export const newAction = (actions: ReportAction[]): ReportAction => ({ id: freshId("a", actions.map((action) => action.id)), what: "", who: null, by_date: null, state: "open", note: null })

/** The notes behind a figure: those of its readings and devices, and those about everything. No devices named: all of them. */
export const notesOn = (notes: ReportNote[], marks: string[], measures: string[], devices: string[]) =>
  notes.filter(
    (note) =>
      marks.includes(note.code) &&
      (!note.measures || note.measures.some((one) => measures.includes(one))) &&
      (!note.devices || devices.length === 0 || note.devices.some((one) => devices.includes(one))),
  )

/** Somebody who may change a report is given what it shows. */
export const mayEdit = (report: Report): report is EditableReport => report.abilities.edit && report.definition !== null

/** The days a report's draft can be prepared on, the usual one first. A weekly one has Mondays only. */
export function scheduleDays(unit: ReportPeriodUnit): { value: ReportScheduleDay; label: string }[] {
  const over = unit === "dates" ? "after the dates" : `after the ${unit}`
  if (unit === "day") return [{ value: "every_day", label: "For every day, on the day after" }, { value: "monday_to_friday", label: "For Monday to Friday, on the day after" }]
  if (unit === "week") return [{ value: "first_day", label: "On Monday, after the week" }]
  const days: { value: ReportScheduleDay; label: string }[] = [{ value: "first_working_day", label: `On the first working day ${over}` }, { value: "first_day", label: `On the first day ${over}` }]
  return unit === "dates" ? days : [...days, { value: "before_meeting", label: "Before a meeting" }]
}

/** `Tue 12 Jan, 08:00`, for a list. */
export const shortMomentIn = (at: string, timeZone: string) => {
  const [weekday, day, month, , , time] = momentIn(at, timeZone).split(" ")
  return `${weekday.slice(0, 3)} ${day} ${month.slice(0, 3)}, ${time}`
}

/** `Tuesday 12 January 2027 at 08:00`, on the clock of a place. */
export function momentIn(at: string, timeZone: string): string {
  const parts = Object.fromEntries(new Intl.DateTimeFormat("en-GB", { weekday: "long", day: "numeric", month: "long", year: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone }).formatToParts(new Date(at)).map((part) => [part.type, part.value]))
  return `${parts.weekday} ${parts.day} ${parts.month} ${parts.year} at ${parts.hour}:${parts.minute}`
}
