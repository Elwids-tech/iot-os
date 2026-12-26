import type { DashboardSource, DashboardView, DeviceProfileParameter, HistorySeries, Measurement } from "@iot-os/api-client"
import type { CardFigure, CardFinding, RowsCardProps } from "@iot-os/ui/components/rows-card"
import { formatNumber } from "@iot-os/ui/lib/format"
import { findingWords, groupState, lastedSince, listNames, type GroupState } from "./compare"
import { readingTime } from "./model"
import type { ConsumptionData } from "./panelData"
import { listed, QUANTITIES, type Found, type PresetDefinition, type Quantity } from "./presets"

/* Turns a preset and one device's readings into what the rows card draws (spec 050). */

const zoneOf = (timezone: DashboardView["timezone"]) => (timezone === "utc" ? { timeZone: "UTC" } : {})
const clock = (at: number, timezone: DashboardView["timezone"]) =>
  new Date(at).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", hourCycle: "h23", ...zoneOf(timezone) })
const day = (at: number, timezone: DashboardView["timezone"]) => new Date(at).toLocaleDateString(undefined, { day: "numeric", month: "short", ...zoneOf(timezone) })
/** "03:10" today, "11 Dec, 03:10" before. */
export function moment(at: number, now: number, timezone: DashboardView["timezone"]) {
  const date = day(at, timezone)
  return date === day(now, timezone) && now - at < 86_400_000 ? clock(at, timezone) : `${date}, ${clock(at, timezone)}`
}

/** Decimals that suit a figure's size, never more than the profile gives; the panel's own choice wins. */
export function decimalsFor(values: (number | null)[], profile?: number, chosen?: number | null) {
  if (typeof chosen === "number") return chosen
  const most = Math.max(...values.map((value) => Math.abs(value ?? 0)))
  const suits = most >= 100 || most === 0 ? 0 : most >= 10 ? 1 : 2
  return Math.min(suits, profile ?? suits)
}

type Parameter = DeviceProfileParameter
const precisionOf = (parameter?: Parameter) => {
  const precision = (parameter?.display as Record<string, unknown> | null | undefined)?.precision
  return typeof precision === "number" ? precision : undefined
}
const factor = (quantity: Quantity, unit: string | null) => (QUANTITIES[quantity] as Record<string, number>)[unit ?? ""] ?? 1

type Read = { value: number | null; unit: string | null; live: boolean; at: number | null }

export type CardInput = {
  preset: PresetDefinition
  found: Found
  readings: Measurement[] | undefined
  presence?: string
  /** The API cannot be reached, so nothing updates. */
  disconnected?: boolean
  /** The panel's own labels and decimals. */
  sources?: DashboardSource[]
  /** The panel's own limit of the comparison. */
  limit?: number
  today?: ConsumptionData
  month?: ConsumptionData
  /** The first row's readings over the last day; asked for only when the sentence needs them. */
  history?: { from: string; series: HistorySeries[][] }
  now: number
  timezone: DashboardView["timezone"]
  /** The site's zone, which cuts days and months, and the zone of whoever looks. */
  siteZone?: string
  viewerZone?: string
}

function reader({ readings, presence }: Pick<CardInput, "readings" | "presence">) {
  return (parameter: Parameter | undefined): Read => {
    const found = parameter && readings?.find((one) => one.parameter_uuid === parameter.uuid)
    const value = typeof found?.value === "number" && Number.isFinite(found.value) ? found.value : null
    return {
      value,
      unit: found?.unit ?? parameter?.unit ?? null,
      live: value !== null && found!.quality === "good" && presence !== "offline",
      at: found && value !== null ? Date.parse(readingTime(found)) : null,
    }
  }
}
/** A reading of the first row as it is compared: its size, in the quantity's own unit. */
const compared = (preset: PresetDefinition) => (value: number, unit: string | null) => Math.abs(value * factor(preset.rows[0].quantity, unit))

/** What the groups say now, or null while one of them does not report or the preset compares nothing. */
export function stateNow(input: Pick<CardInput, "preset" | "found" | "readings" | "presence" | "limit">): GroupState | null {
  const { preset, found } = input
  const reads = found.rows[0].readings.map(reader(input))
  if (!preset.comparison || !reads.every((one) => one.live)) return null
  return groupState(reads.map((one) => compared(preset)(one.value!, one.unit)), input.limit ?? preset.comparison.limit, preset.comparison)
}

const used = (data: ConsumptionData | undefined) =>
  data?.increase.points.length ? data.increase.points.reduce((sum, point) => sum + point.increase, 0) : null
const offsetNow = (zone: string, now: number) => new Date(now).toLocaleString("en-US", { timeZone: zone, dateStyle: "short", timeStyle: "short" })

/** Everything the card draws. */
export function presetCard(input: CardInput): Omit<RowsCardProps, "box"> {
  const { preset, found, presence, now, timezone } = input
  const read = reader(input)
  const rows = found.rows.map((row) => ({ ...row, reads: row.readings.map(read) }))
  const lead = rows[0].reads
  const chosen = (parameter?: Parameter) => input.sources?.find((source) => source.parameter_uuid === parameter?.uuid)?.precision
  const figure = (value: number | null, unit: string | null | undefined, decimals: number): CardFigure => ({
    value: value === null ? null : formatNumber(value, decimals),
    unit: unit ?? undefined,
  })
  const everything = listed(found).map(read)
  const grouped = rows.flatMap((row) => row.reads)
  const waiting = everything.every((one) => one.value === null)
  const reporting = lead.filter((one) => one.live)
  const old = !waiting && !reporting.length
  const lastAt = Math.max(...grouped.flatMap((one) => one.at ?? []), -Infinity)

  const state = stateNow(input)
  const limit = input.limit ?? preset.comparison?.limit ?? 0
  let finding: CardFinding | null = null
  if (state && preset.comparison) {
    const rule = preset.comparison
    const lasted = input.history
      ? lastedSince(state, input.history.series, Date.parse(input.history.from), now, (values) => groupState(values, limit, rule), compared(preset))
      : null
    finding = findingWords(state, rule, { names: found.groups, lasted, limit, now, moment: (at) => moment(at, now, timezone) })
  } else if (reporting.length && reporting.length < lead.length) {
    // Some groups report and some do not: nothing can be said about how they compare.
    const latest = Math.max(...lead.filter((one) => !one.live).map((one) => one.at ?? -Infinity))
    const silent = listNames(found.groups.filter((_, index) => !lead[index].live))
    finding = { head: Number.isFinite(latest) ? `${silent}: no new reading since ${moment(latest, now, timezone)}` : `${silent}: no reading yet` }
  }
  const marked = finding?.warning && state && "group" in state ? state.group : -1

  const use = read(found.use)
  const useFigure = (data: ConsumptionData | undefined) => {
    const value = used(data)
    return figure(value, data?.increase.unit ?? use.unit, decimalsFor([value], precisionOf(found.use), chosen(found.use)))
  }
  const elsewhere = input.siteZone && input.viewerZone && offsetNow(input.siteZone, now) !== offsetNow(input.viewerZone, now)
  const month = useFigure(input.month)

  /** The profile's own reading or calculation when it marks one, else the product of two rows, added up. */
  const wholeFigure = ({ label, quantity, product }: PresetDefinition["figures"][number], parameter: Parameter | undefined) => {
    if (parameter) {
      const one = read(parameter)
      return [{ label, ...figure(one.live ? one.value : null, one.unit, decimalsFor([one.value], precisionOf(parameter), chosen(parameter))) }]
    }
    const factors = product?.of.map((of) => rows.find((row) => row.quantity === of && row.readings.every(Boolean)))
    // A device that never gives one of the two has no such figure, which is not an unknown one.
    if (!product || !factors?.every((row) => row !== undefined)) return []
    const known = factors.every((row) => row.reads.every((one) => one.live))
    const sum = known
      ? found.groups.reduce((total, _, group) => total + factors.reduce((all, row) => all * row.reads[group].value! * factor(row.quantity, row.reads[group].unit), 1), 0) / factor(quantity, product.unit)
      : null
    return [{ label, ...figure(sum, product.unit, decimalsFor([sum])) }]
  }

  return {
    headline: preset.use && {
      label: `Today, from 00:00${elsewhere ? " site time" : ""}`,
      // A device that does not report has not used 0 today: nobody knows.
      ...(use.live ? useFigure(input.today) : { value: null }),
    },
    columns: found.groups.map((name, index) => ({ name, marked: index === marked })),
    rows: rows.map((row) => {
      const sizes = row.reads.map((one) => (one.value === null ? 0 : Math.abs(one.value * factor(row.quantity, one.unit))))
      const largest = Math.max(...sizes)
      return {
        label: row.label,
        cells: row.reads.map((one, index) => ({
          ...figure(one.value, one.unit, decimalsFor(row.reads.map((each) => each.value), precisionOf(row.readings[index]), chosen(row.readings[index]))),
          old: one.value !== null && !one.live,
          // One bar has nothing to be measured against.
          ...(row.bar && sizes.length > 1 ? { share: largest > 0 ? sizes[index] / largest : 0 } : {}),
        })),
      }
    }),
    finding,
    age: old && Number.isFinite(lastAt) ? `Last readings, ${moment(lastAt, now, timezone)}` : null,
    figures: [
      ...preset.figures.flatMap((one, index) => wholeFigure(one, found.figures[index])),
      ...(found.use ? [{ label: use.at !== null && !use.live && month.value !== null ? `This month, only to ${day(use.at, timezone)}` : "This month", ...month }] : []),
    ],
    state: input.disconnected
      ? { tone: "muted", label: "Not updating" }
      : waiting
        ? { tone: "muted", label: "Waiting for first data" }
        : presence === "offline"
          ? { tone: "warning", label: "Device offline" }
          : old
            ? { tone: "warning", label: "No new readings" }
            : everything.some((one) => one.value !== null && !one.live)
              ? { tone: "warning", label: "Some readings are old" }
              : { tone: "good", label: "Live" },
    total: !preset.use
      ? null
      : !found.use
        ? preset.use.unmarked
        : use.value === null
          ? null
          : `${preset.use.total} ${formatNumber(use.value, decimalsFor([use.value], precisionOf(found.use), chosen(found.use)))}${use.unit ? ` ${use.unit}` : ""}`,
  }
}
