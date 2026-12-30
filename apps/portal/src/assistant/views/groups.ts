import type { AssistantGroupsDefinition, AssistantViewPeriod, GroupFigure, GroupFigures, GroupFiguresQuery, GroupRow, OpenedGroup } from "@iot-os/api-client"
import { OTHERS_COLOR, SHARE_COLORS } from "@iot-os/charts"
import { formatNumber } from "@iot-os/ui/lib/format"
import { periodLabel } from "../pageContext"
import { signed, withUnit } from "./model"

/* Groups of devices below an answer (spec 046 US8): what is asked again, and its rows in words. */

export type Draw = AssistantGroupsDefinition["draw"]

/** What the card asks each time somebody looks. */
export function groupsQuery(definition: AssistantGroupsDefinition, period: AssistantViewPeriod, opened?: OpenedGroup): GroupFiguresQuery {
  const { within, by, level, figure, readings, limit, count_together, compared, timed } = definition
  return {
    within,
    by,
    ...(level && { level }),
    figure,
    ...(readings.length > 0 && { readings }),
    ...(timed && "from" in period && { from: period.from, to: period.to }),
    ...(compared && { compared_from: compared.from, compared_to: compared.to }),
    ...(limit !== null && { limit }),
    ...(count_together.length > 0 && { count_together }),
    ...(opened && { opened }),
  }
}

/** A row as it is drawn. `apart` is one that is no group, such as what is directly at the place. */
export type Row = {
  key: string
  name: string
  /** Where a place is, which tells two of one name apart. */
  path?: string
  device?: string
  /** What opening it asks for. */
  opens?: OpenedGroup
  apart: boolean
  figure: GroupFigure
}

export function groupRow(group: GroupRow): Row {
  const { place, profile, device, tag, others } = group
  const row = { apart: false, figure: group }
  if (place) return { ...row, key: place.uuid, name: place.name, path: place.path, opens: { entity_uuid: place.uuid } }
  if (profile) return { ...row, key: profile.uuid, name: profile.name, opens: { profile_uuid: profile.uuid } }
  if (device) return { ...row, key: device.uuid, name: device.name, device: device.uuid }
  if (tag) return { ...row, key: `tag ${tag}`, name: tag, opens: { tag } }
  return { ...row, key: "others", name: `${others} others`, apart: true }
}

/** The groups, and what is in none of them. */
export function groupRows(answer: GroupFigures): Row[] {
  const rows = answer.groups.map(groupRow)
  // Two of one name show where they are.
  for (const row of rows) if (rows.filter(({ name }) => name === row.name).length < 2) delete row.path
  if (answer.directly_here) rows.push({ key: "here", name: "Directly at the place", apart: true, figure: answer.directly_here })
  if (answer.without_a_tag) rows.push({ key: "untagged", name: "Without a tag", apart: true, figure: answer.without_a_tag })
  return rows
}

/** What a row's bar stands for: its figure, or the devices that are offline. */
export const sizeOf = (figure: GroupFigure) => (figure.offline !== undefined ? figure.offline : (figure.value ?? null))

export function valueText(figure: GroupFigure, unit: string | null | undefined): string {
  if (figure.offline !== undefined) return `${figure.offline} of ${figure.devices} offline`
  if (figure.value === null || figure.value === undefined) return "No readings"
  return figure.value_text ?? withUnit(figure.value, unit ?? null)
}

/** "+320 kWh (+12%)", or null where there is nothing to compare. */
export function changeText(figure: GroupFigure, unit: string | null | undefined): string | null {
  const { difference, difference_percent: percent } = figure
  if (difference === null || difference === undefined) return null
  // Of a share of time, the difference is in points and not a part of the share.
  const text = signed(difference, figure.difference_text ?? withUnit(difference, unit === "%" ? "points" : (unit ?? null)))
  return percent === undefined ? text : `${text} (${signed(percent, `${percent}%`)})`
}

/** From and to of the bars, which always have zero. */
export function scaleOf(rows: Row[]) {
  const values = rows.flatMap(({ figure }) => [sizeOf(figure), figure.compared ?? null]).filter((value) => value !== null)
  return { lowest: Math.min(0, ...values), highest: Math.max(0, ...values) }
}

export type Part = { row: string; name: string; text: string; share: number; color: string }

/**
 * The parts of the whole, as a report has them: one decimal, rounded by the largest remainder so
 * that they add up to 100, and the smallest together. Null when the groups are not one whole.
 */
export function partsOf(answer: GroupFigures, rows: Row[]): { parts: Part[]; texts: Map<string, { text: string; color: string }> } | null {
  const with_ = rows.filter(({ figure }) => figure.value !== null && figure.value !== undefined)
  const total = with_.reduce((sum, { figure }) => sum + figure.value!, 0)
  if (!answer.together || total <= 0 || with_.length < 2 || with_.some(({ figure }) => figure.share_percent === undefined || figure.value! < 0)) return null
  const sorted = [...with_].sort((a, b) => b.figure.value! - a.figure.value!)
  const exact = sorted.map(({ figure }) => (figure.value! / total) * 1000)
  const tenths = exact.map(Math.floor)
  const left = 1000 - tenths.reduce((sum, one) => sum + one, 0)
  exact
    .map((one, i) => ({ i, rest: one - tenths[i] }))
    .sort((a, b) => b.rest - a.rest)
    .slice(0, left)
    .forEach(({ i }) => tenths[i]++)
  const written = (size: number) => `${size / 10}%`
  const whole = sorted.length > SHARE_COLORS.length ? SHARE_COLORS.length : sorted.length
  const texts = new Map(sorted.map((row, i) => [row.key, { text: written(tenths[i]), color: i < whole ? SHARE_COLORS[i] : OTHERS_COLOR }]))
  const parts = sorted.slice(0, whole).map((row, i) => ({ row: row.key, name: row.name, text: written(tenths[i]), share: tenths[i] / 1000, color: SHARE_COLORS[i] }))
  const rest = tenths.slice(whole).reduce((sum, one) => sum + one, 0)
  if (sorted.length > whole) parts.push({ row: "rest", name: "Others", text: written(rest), share: rest / 1000, color: OTHERS_COLOR })
  return { parts, texts }
}

const FIGURES: Record<string, string> = {
  total: "Total",
  per_day: "Average per day",
  highest_bucket: "Highest day",
  lowest_bucket: "Lowest day",
  average: "Average of readings",
  average_over_time: "Average over time",
  lowest: "Lowest",
  highest: "Highest",
  changes: "Changes",
  latest_average: "Average of the latest values",
  latest_lowest: "Lowest of the latest values",
  latest_highest: "Highest of the latest values",
  devices_now: "Devices offline now",
  alerts: "Alerts",
}

/** What was worked out, in words. */
export function figureLabel(figure: string, limit: number | null): string {
  const share = figure.startsWith("share:")
  const one = share ? figure.slice("share:".length) : figure
  const time = share ? "Share of time" : "Time"
  const at = limit === null ? "the limit" : formatNumber(limit)
  if (one === "time_above") return `${time} at or above ${at}`
  if (one === "time_below") return `${time} below ${at}`
  if (one === "times_above") return `Times it rose to ${at}`
  if (one.startsWith("time_in:")) {
    const state = one.slice("time_in:".length)
    return `${time} ${{ true: "on", false: "off" }[state] ?? `in ${state}`}`
  }
  return FIGURES[one] ?? one
}

/** "1 to 30 Nov 2026" for whole days, which most periods are; else both ends with their times. */
export function daysLabel(from: string, to: string, timeZone = "UTC"): string {
  const parts = (iso: number, options: Intl.DateTimeFormatOptions) => new Intl.DateTimeFormat("en-GB", { timeZone, hourCycle: "h23", ...options }).format(iso)
  const [start, end] = [Date.parse(from), Date.parse(to)]
  if (![start, end].every((at) => parts(at, { hour: "2-digit", minute: "2-digit" }) === "00:00") || end <= start) return periodLabel(from, to, timeZone)
  const [first, last] = [start, end - 1].map((at) => ({ day: parts(at, { day: "numeric" }), month: parts(at, { month: "short" }), year: parts(at, { year: "numeric" }) }))
  const whole = `${last.day} ${last.month} ${last.year}`
  if (first.year !== last.year) return `${first.day} ${first.month} ${first.year} to ${whole}`
  if (first.month !== last.month) return `${first.day} ${first.month} to ${whole}`
  return first.day === last.day ? whole : `${first.day} to ${whole}`
}

const listed = (names: string[], of: number) => names.join(", ") + (of > names.length ? ` and ${of - names.length} more` : "")

const WHY: Record<string, string> = {
  no_readings: "No readings in the period",
  other_unit: "In another unit",
  no_fitting_reading: "Without this reading",
  no_place: "Without a place",
}

/** What the figures leave out, and what else was found, a sentence each. */
export function remarksOf(answer: GroupFigures): string[] {
  return [
    ...(answer.above_others ?? []).map(
      ({ devices, value, measured_below, meters_below }) =>
        `Not added: ${devices.map(({ name }) => name).join(", ")}${value === null ? "" : `, ${withUnit(value, answer.unit ?? null)}`}. It measures what ${meters_below} others below it do${
          measured_below === null ? "" : `, ${withUnit(measured_below, answer.unit ?? null)} together`
        }.`,
    ),
    ...(answer.not_in_it ?? []).map(({ why, devices, names, first }) => `${WHY[why] ?? first ?? "Not read"}: ${listed(names, devices)}.`),
    ...(answer.groups_without_a_figure ? [`Nothing to show for ${listed(answer.groups_without_a_figure.names, answer.groups_without_a_figure.groups)}.`] : []),
    ...answer.notes.map(({ message }) => message),
  ]
}

/** The groups as a file: plain numbers, durations in seconds. */
export function groupsCsv(answer: GroupFigures, rows: Row[]): unknown[][] {
  const now = answer.figure === "devices_now"
  const line = (name: string, path: string | undefined, figure: GroupFigure) =>
    now
      ? [name, path, figure.devices, figure.online, figure.offline, figure.unknown, figure.never_seen]
      : [name, path, figure.devices, figure.value, answer.unit, figure.share_percent, figure.compared, figure.difference, figure.difference_percent, figure.covered_percent]
  return [
    now
      ? ["group", "path", "devices", "online", "offline", "unknown", "never_seen"]
      : ["group", "path", "devices", "value", "unit", "share_percent", "compared", "difference", "difference_percent", "covered_percent"],
    ...rows.map((row, i) => line(row.name, answer.groups[i]?.place?.path, row.figure)),
    ...(answer.together ? [line("Together", undefined, answer.together)] : []),
  ]
}
