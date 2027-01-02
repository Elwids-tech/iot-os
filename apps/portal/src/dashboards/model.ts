import type {
  ThresholdLevel,
  AssistantPanelChanges,
  Dashboard,
  DashboardBand,
  DashboardLayout,
  DashboardRange,
  DashboardSource,
  DashboardView,
  DashboardWidget,
  DeviceDetail,
  Measurement,
} from "@iot-os/api-client"
import { configurationProfile } from "@iot-os/api-client"
import { verticalCompactor } from "react-grid-layout/core"
import { csvCell, isColorSource } from "../history/model"
import { TONE_COLOR } from "./profileDisplay"
import { PRESETS as CARDS } from "./presets"
import { rowsError } from "./statRows"
import { MAX_BOARD_READINGS } from "./stateWords"
import { clientId } from "../lib/client-id"

export const DEFAULT_VIEW: DashboardView = {
  range: { mode: "relative", preset: "6h" },
  timezone: "browser",
  refresh: 5,
}
export const PRESETS = {
  "15m": 900000,
  "1h": 3600000,
  "6h": 21600000,
  "24h": 86400000,
  "7d": 604800000,
  "30d": 2592000000,
} as const
export const PRESET_LABELS = {
  "15m": "Last 15 minutes",
  "1h": "Last 1 hour",
  "6h": "Last 6 hours",
  "24h": "Last 24 hours",
  "7d": "Last 7 days",
  "30d": "Last 30 days",
}
// Saved colours must be hex. The defaults are palette slots: they render through the
// widget series variables (--widget-series-1..6: brand, teal, grey, then the skin's
// series 4..6), so panels follow the theme and a later brand colour.
export const COLORS = [
  "#3987e5",
  "#d95926",
  "#199e70",
  "#c98500",
  "#d55181",
  "#9085e9",
]
const LEGACY_COLORS = [
  "#2563eb",
  "#16a34a",
  "#d97706",
  "#9333ea",
  "#dc2626",
  "#0891b2",
]
/** A default palette colour as its widget series variable; a custom colour stays as chosen. */
export function seriesColor(color: string) {
  const value = color.toLowerCase()
  const index = Math.max(COLORS.indexOf(value), LEGACY_COLORS.indexOf(value))
  return index < 0 ? color : `var(--widget-series-${index + 1})`
}
export const NEUTRAL: DashboardBand = { label: "Current", color: "#64748b" }
/** Consumption: the most counters one panel shows (the API accepts the same). */
export const MAX_COUNTERS = 30
/** The most counters whose bars are easy to compare beside each other. */
const SIDE_BY_SIDE = 4
/**
 * Whether a new consumption panel adds its counters up: more than a few, each of a device of
 * its own. Two counters of one device, such as energy in and out, do not add up to anything.
 * The API has the same rule (`Stacks`).
 */
export const stacksUsage = (sources: Pick<DashboardSource, "device_uuid">[]) =>
  sources.length > SIDE_BY_SIDE && new Set(sources.map((s) => s.device_uuid)).size === sources.length
/** State history: the most values one parameter can colour (the API accepts the same). */
export const MAX_STATE_COLORS = 50
/**
 * Band colours the server saves for a named tone, as listed in
 * contracts/dashboards/v1/panel-suggestions.fixture.json (the dashboard assistant).
 */
export const TONE_BANDS = {
  good: "#006133",
  info: "#0056cf",
  warning: "#844600",
  critical: "#be1218",
} as const
/** The colour a threshold range has until it gets its own (spec 048). */
export const LEVEL_COLORS: Record<ThresholdLevel, string> = {
  normal: TONE_BANDS.good,
  warning: TONE_BANDS.warning,
  critical: TONE_BANDS.critical,
}
/** Neutral bands read as muted text colour and tone bands as the skin's tone colours, in every skin. */
export function bandColor(color: string) {
  if (color === NEUTRAL.color) return "var(--muted-foreground)"
  const tone = (Object.keys(TONE_BANDS) as (keyof typeof TONE_BANDS)[]).find(
    (key) => TONE_BANDS[key] === color.toLowerCase(),
  )
  return tone ? TONE_COLOR[tone] : color
}
export const PANEL_LABELS: Record<DashboardWidget["type"], string> = {
  status: "Status",
  timeseries: "Time series",
  gauge: "Gauge",
  table: "Table",
  controls: "Controls",
  device_health: "Device health",
  state_history: "State history",
  color_history: "Colour history",
  location: "GPS map",
  alerts: "Alerts",
  text: "Text",
  consumption: "Consumption",
}
export const numeric = (source: Pick<DashboardSource, "data_type">) =>
  ["number", "integer"].includes(source.data_type)
export const sourceKey = (
  s: Pick<DashboardSource, "device_uuid" | "parameter_uuid">,
) => `${s.device_uuid}:${s.parameter_uuid}`
export const dashboardPath = (org: string, id?: string) =>
  `/organizations/${encodeURIComponent(org)}/dashboards${id ? "/" + encodeURIComponent(id) : ""}`
/** The most dashboards one panel leads to; the API holds the same limit. */
export const MAX_LINKS = 10
export function newWidget(type: DashboardWidget["type"]): DashboardWidget {
  return {
    id: clientId(),
    schema_version: 2,
    type,
    title: PANEL_LABELS[type],
    description: "",
    config:
      type === "controls"
        ? { sources: [], columns: "auto" }
        : type === "location"
          ? { sources: [], location_device_uuids: [], show_trails: true, show_labels: true, trail_window: "24h" }
        : type === "gauge"
          ? { sources: [], min: 0, max: 100 }
          : type === "text"
            ? { sources: [], text: "" }
            : type === "device_health"
              ? { sources: [], devices: [] }
              : type === "consumption"
                ? { sources: [], bucket: "auto", period: "dashboard" }
                : { sources: [] },
  }
}
/** Profile display.precision for a source's parameter, used when the panel sets none. */
export function profilePrecision(
  device: DeviceDetail | undefined,
  parameterUuid: string,
): number | undefined {
  const precision = appliedParameters(device).find(
    (parameter) => parameter.uuid === parameterUuid,
  )?.display?.precision
  return typeof precision === "number" ? precision : undefined
}
export function appliedParameters(device?: DeviceDetail) {
  const id =
    device?.applied_configuration_uuid ??
    device?.last_applied_configuration_uuid
  const configuration = device?.configurations.find((c) => c.uuid === id)
  return configuration ? configurationProfile(configuration).parameters : []
}
export function thresholdError(source: DashboardSource): string | null {
  if (!source.base.label.trim()) return "Give the Base threshold a name."
  if (source.thresholds.some((t) => !Number.isFinite(t.value)))
    return "Enter a value for each threshold."
  if (
    new Set(source.thresholds.map((t) => t.value)).size !==
    source.thresholds.length
  )
    return "Two thresholds have the same value."
  if (source.thresholds.some((t) => !t.label.trim()))
    return "Give every threshold a name."
  return null
}
export function widgetError(widget: DashboardWidget): string | null {
  if (!widget.title.trim()) return "Enter a panel title."
  if (widget.type === "location")
    return widget.config.location_device_uuids?.length || widget.config.workflow_uuid ? null : "Choose at least one GPS device."
  if (widget.type === "alerts") return widget.config.workflow_uuid ? null : "Choose a workflow."
  if (widget.type === "text")
    return widget.config.text?.trim() ? null : "Enter the panel text."
  if (widget.type === "device_health") {
    const count = widget.config.devices?.length ?? 0
    return !count
      ? "Add at least one device."
      : count > 50
        ? "Add up to 50 devices."
        : null
  }
  if (!widget.config.sources.length) return widget.config.preset ? "Choose the device this card shows." : "Add at least one parameter."
  if (widget.type === "status") {
    const limit = widget.config.compare_limit
    if (limit !== undefined && !(limit >= 0 && limit <= 100)) return "The limit must be more than 0 and at most 100 percent."
    const rows = rowsError(widget.config)
    if (rows) return rows
  }
  for (const source of widget.config.sources) {
    if (
      source.precision !== null &&
      (!Number.isInteger(source.precision) ||
        source.precision < 0 ||
        source.precision > 10)
    )
      return "Precision must be a whole number from 0 to 10."
    const error = thresholdError(source)
    if (error) return `${source.label}: ${error}`
  }
  if (widget.type === "gauge") {
    const { min, max } = widget.config
    if (!Number.isFinite(min) || !Number.isFinite(max) || min! >= max!)
      return "Enter a maximum greater than the minimum."
    if (widget.config.sources.length > 4)
      return "A gauge shows up to 4 parameters."
    if (widget.config.sources.some((s) => !numeric(s)))
      return "Gauges require numeric parameters."
  }
  if (widget.type === "consumption") {
    if (widget.config.sources.some((s) => !numeric(s)))
      return "Consumption requires counter parameters."
    if (widget.config.sources.length > MAX_COUNTERS)
      return `A consumption panel shows up to ${MAX_COUNTERS} counters.`
    if (new Set(widget.config.sources.map((s) => s.unit ?? "")).size > 1)
      return "Use counters with the same unit, or add a separate panel."
    if ((widget.config.period ?? "dashboard") !== "dashboard" && (widget.config.bucket ?? "auto") !== "auto")
      return "Calendar periods choose their own bars."
  }
  if (widget.type === "timeseries") {
    if (widget.config.sources.some((s) => !numeric(s)))
      return "Time series requires numeric parameters."
    if (new Set(widget.config.sources.map((s) => s.unit ?? "")).size > 1)
      return "Use parameters with the same unit, or add a separate chart."
  }
  if (
    widget.type === "state_history" &&
    widget.config.sources.some(
      (source) => !["boolean", "enum"].includes(source.data_type),
    )
  )
    return "State history requires boolean or enum parameters."
  if (widget.type === "state_history" && widget.config.layout && widget.config.sources.length > MAX_BOARD_READINGS)
    return `A board shows up to ${MAX_BOARD_READINGS} parameters.`
  if (
    widget.type === "color_history" &&
    widget.config.sources.some((source) => !isColorSource(source))
  )
    return "Colour history requires parameters configured as colour controls."
  return null
}
/** When the value shown was read: the last valid one's time while a newer reading is invalid. */
export const readingTime = (reading: Measurement) =>
  reading.last_valid_received_at &&
  reading.value !== null &&
  reading.value !== undefined
    ? reading.last_valid_received_at
    : reading.received_at
export function bandFor(
  source: DashboardSource,
  reading?: Measurement,
): DashboardBand {
  if (!reading) return { ...NEUTRAL, label: "No reading" }
  if (reading.quality !== "good") return { ...NEUTRAL, label: reading.quality }
  if (reading.value === null || reading.value === undefined)
    return { ...NEUTRAL, label: "No reading" }
  if (typeof reading.value !== "number") return NEUTRAL
  const value = reading.value
  return (
    [...source.thresholds]
      .sort((a, b) => a.value - b.value)
      .filter((t) => value >= t.value)
      .at(-1) ?? source.base
  )
}
/** Coloured band segments of a gauge scale, as percentages of min..max. */
export function gaugeSegments(source: DashboardSource, min: number, max: number) {
  const span = max - min
  const bands = [
    { value: -Infinity, ...source.base },
    ...[...source.thresholds].sort((a, b) => a.value - b.value),
  ]
  return bands
    .map((band, index) => {
      const from = Math.max(min, band.value)
      const to = Math.min(max, bands[index + 1]?.value ?? Infinity)
      return {
        label: band.label,
        color: band.color,
        from: ((from - min) / span) * 100,
        to: ((to - min) / span) * 100,
      }
    })
    .filter((segment) => segment.to > segment.from)
}
/**
 * A source's bands as value ranges for shading a chart: below the first
 * threshold is the base band, then each threshold's band up to the next.
 * Neutral bands are left out, since shading them adds nothing.
 */
export function valueBands(source: DashboardSource) {
  const bands = [
    { value: null as number | null, ...source.base },
    ...[...source.thresholds].sort((a, b) => a.value - b.value),
  ]
  return bands
    .map((band, index) => ({
      from: band.value,
      to: bands[index + 1]?.value ?? null,
      color: band.color,
      label: band.label,
    }))
    .filter((band) => band.color !== NEUTRAL.color)
}
export function resolveRange(range: DashboardRange, now = Date.now()) {
  return range.mode === "relative"
    ? {
        from: new Date(now - PRESETS[range.preset]).toISOString(),
        to: new Date(now).toISOString(),
      }
    : { from: range.from, to: range.to }
}
/**
 * How often a relative range re-reads its history: the dashboard's refresh,
 * but never more often than 1/4000 of the span. Six hours still refresh
 * every few seconds; a month re-reads about every 11 minutes instead of
 * re-reading every stored sample every few seconds.
 */
export function historyRefresh(view: DashboardView): number | false {
  if (view.range.mode !== "relative" || !view.refresh) return false
  return Math.max(view.refresh * 1000, Math.round(PRESETS[view.range.preset] / 4000))
}
/** Matches the default measurement retention, so a full year plus a month can be compared. */
export const MAX_ABSOLUTE_DAYS = 400
export function absoluteError(
  from: string,
  to: string,
  now = Date.now(),
): string | null {
  const start = Date.parse(from),
    end = Date.parse(to)
  if (!Number.isFinite(start) || !Number.isFinite(end))
    return "Enter valid From and To dates and times."
  if (end <= start) return "To must be after From."
  if (end > now) return "To cannot be in the future."
  if (end - start > MAX_ABSOLUTE_DAYS * 86_400_000)
    return `Choose a range of ${MAX_ABSOLUTE_DAYS} days or less. Available data also depends on device retention.`
  return null
}
export function readView(
  params: URLSearchParams,
  defaults: DashboardView,
): DashboardView {
  let range = defaults.range
  const from = params.get("from"),
    to = params.get("to"),
    preset = params.get("range")
  if (preset && preset in PRESETS)
    range = { mode: "relative", preset: preset as keyof typeof PRESETS }
  else if (from && to && !absoluteError(from, to))
    range = {
      mode: "absolute",
      from: new Date(from).toISOString(),
      to: new Date(to).toISOString(),
    }
  const timezone = params.get("timezone"),
    refresh = Number(params.get("refresh"))
  return {
    range,
    timezone:
      timezone === "utc" || timezone === "browser"
        ? timezone
        : defaults.timezone,
    refresh:
      params.has("refresh") && [0, 5, 10, 30, 60].includes(refresh)
        ? (refresh as DashboardView["refresh"])
        : defaults.refresh,
  }
}
export function writeView(params: URLSearchParams, view: DashboardView) {
  const next = new URLSearchParams(params)
  for (const key of ["range", "from", "to"]) next.delete(key)
  if (view.range.mode === "relative") next.set("range", view.range.preset)
  else {
    next.set("from", view.range.from)
    next.set("to", view.range.to)
  }
  next.set("timezone", view.timezone)
  next.set("refresh", String(view.refresh))
  return next
}
export function dateInput(iso: string, timezone: DashboardView["timezone"]) {
  const d = new Date(iso)
  return new Date(
    d.getTime() - (timezone === "browser" ? d.getTimezoneOffset() * 60000 : 0),
  )
    .toISOString()
    .slice(0, 19)
}
export function inputDate(value: string, timezone: DashboardView["timezone"]) {
  const date = new Date(value + (timezone === "utc" ? "Z" : ""))
  // Reject nonexistent local times during the spring DST transition.
  return Number.isFinite(date.getTime()) &&
    dateInput(date.toISOString(), timezone).slice(0, value.length) === value
    ? date.toISOString()
    : ""
}
/**
 * Axis ticks sized to the range: time of day within a day; within a week,
 * the day at midnight and the time otherwise; beyond that, the date.
 */
export function tickFormatter(span: number, timezone: DashboardView["timezone"]) {
  const zone = timezone === "utc" ? { timeZone: "UTC" } : {}
  const time = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit", hourCycle: "h23", ...zone })
  const day = new Intl.DateTimeFormat(undefined, { weekday: "short", day: "numeric", ...zone })
  const date = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric", ...zone })
  return (value: number) => {
    if (span > PRESETS["7d"]) return date.format(value)
    const clock = time.format(value)
    return span > PRESETS["24h"] && clock === "00:00" ? day.format(value) : clock
  }
}
/** Min, average, max and last of the non-empty values, in time order. */
export function seriesStats(values: Array<number | null>) {
  const known = values.filter((value): value is number => value !== null)
  if (!known.length) return null
  return {
    min: Math.min(...known),
    avg: known.reduce((sum, value) => sum + value, 0) / known.length,
    max: Math.max(...known),
    last: known[known.length - 1],
  }
}
export function toCsv(rows: unknown[][]) {
  return (
    rows
      .map((row) =>
        row
          .map((cell) =>
            csvCell(
              typeof cell === "object" && cell !== null
                ? JSON.stringify(cell)
                : cell,
            ),
          )
          .join(","),
      )
      .join("\r\n") + "\r\n"
  )
}
/** Save text as a file through a temporary link. */
export function saveFile(name: string, content: string, type: string) {
  const href = URL.createObjectURL(new Blob([content], { type }))
  const link = document.createElement("a")
  link.href = href
  link.download = name
  document.body.append(link)
  link.click()
  link.remove()
  globalThis.setTimeout(() => URL.revokeObjectURL(href), 0)
}
export const fileName = (value: string) =>
  value
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "") || "dashboard"
export function timeLabel(value: string, timezone: DashboardView["timezone"]) {
  return new Date(value).toLocaleString(undefined, {
    ...(timezone === "utc" ? { timeZone: "UTC" } : {}),
    timeZoneName: "short",
  })
}
/** Columns per breakpoint of the dashboard grid. */
export const GRID_COLUMNS: Record<string, number> = { lg: 12, md: 10, sm: 6, xs: 1, xxs: 1 }

/**
 * One grid row is half of the original 48 px row, so a panel resizes in 24 px steps.
 * Rows are measured with the gap between panels: two rows and their gap span exactly
 * one original row in every skin, which is why saved layouts were doubled (y and h)
 * when rows were halved.
 */
export const ROW_PITCH = 24
/** The same with the gap the usual skin keeps between panels. */
const SPACED_PITCH = 28
/** The tallest panel, in rows (the API accepts the same). */
export const MAX_ROWS = 200
/** New panels: half the columns wide and this many rows high, as the API places them. */
export const NEW_PANEL_ROWS = 12
/**
 * How large a new panel is on the computer's grid: a card made for one device is narrower
 * than the half width other panels start with, and a board of states is wider. The API places
 * panels the same way.
 */
export const newPanelSize = (panel?: { config?: Partial<Pick<DashboardWidget["config"], "preset" | "layout" | "sources">> }) => {
  const config = panel?.config
  if (config?.preset) return CARDS[config.preset].size
  if (config?.layout === "wall") return { w: GRID_COLUMNS.lg, h: 30 }
  // 33 pixels a row and 260 for the rest, as the API places them.
  if (config?.layout === "board") return { w: GRID_COLUMNS.lg, h: Math.min(45, Math.ceil((33 * Math.max(config.sources?.length ?? 0, 2) + 260) / SPACED_PITCH)) }
  return { w: GRID_COLUMNS.lg / 2, h: NEW_PANEL_ROWS }
}
export const rowHeight = (gap: number) => ROW_PITCH - gap / 2
/** The fewest rows that fit `pixels` of panel height. */
export const rowsFor = (pixels: number, gap: number) =>
  Math.min(MAX_ROWS, Math.max(1, Math.ceil((pixels + gap) / (rowHeight(gap) + gap))))

/**
 * Panels float up to the panel above them or to the top of the dashboard, as
 * in Grafana, so an accidental drag never leaves a panel stranded below a gap.
 * The grid draws layouts this way; compacting before saving keeps the stored
 * layout equal to what viewers see, and resolves overlaps by pushing down.
 */
export function compactLayouts(layouts: DashboardLayout, columns = GRID_COLUMNS): DashboardLayout {
  return Object.fromEntries(
    Object.entries(layouts).map(([key, items]) => [
      key,
      verticalCompactor
        .compact(
          (items ?? []).map(({ i, x, y, w, h }) => ({ i, x, y, w, h })),
          columns[key] ?? 12,
        )
        .map(({ i, x, y, w, h }) => ({ i, x, y, w, h })),
    ]),
  )
}

/** The dashboard as the grid draws it, for every copy the editor compares or saves. */
export function withCompactLayouts<T extends { layouts: DashboardLayout }>(dashboard: T): T {
  return { ...dashboard, layouts: compactLayouts(dashboard.layouts) }
}

export function cleanLayouts(layouts: DashboardLayout): DashboardLayout {
  return Object.fromEntries(
    Object.entries(layouts).map(([key, items]) => [
      key,
      (items ?? []).map(({ i, x, y, w, h }) => ({ i, x, y, w, h })),
    ]),
  )
}

/**
 * Phones: the fewest grid rows a panel gets, by kind, so each
 * stays readable (spec 033, FR-006). Stat-like panels 6, charts and maps 12, tables and
 * lists 16; other kinds keep their own height.
 */
export const PHONE_MIN_ROWS: Partial<Record<DashboardWidget["type"], number>> = {
  status: 6,
  gauge: 6,
  timeseries: 12,
  state_history: 12,
  color_history: 12,
  consumption: 12,
  location: 12,
  table: 16,
  alerts: 16,
}

/** On a phone a board's strips stand under the names and a wall is one column, so both are as tall as their readings need. */
const phoneBoardRows = ({ layout, sources }: Pick<DashboardWidget["config"], "layout" | "sources">) =>
  layout === "board" ? Math.ceil((52 * sources.length + 330) / SPACED_PITCH) : layout === "wall" ? Math.ceil((132 * sources.length + 100) / SPACED_PITCH) : 0

type PhoneWidget = Pick<DashboardWidget, "id" | "type"> & Partial<Pick<DashboardWidget, "config">>

/** One gauge or one figure stays readable at half a phone's width; everything else takes all of it. */
const readsAtHalf = ({ type, config }: PhoneWidget) =>
  (type === "gauge" || (type === "status" && !config?.preset && config?.layout !== "rows")) && (config?.sources?.length ?? 1) === 1

/** The grid's columns on a phone: two stand side by side only where each keeps this much, in rem. */
const PHONE_HALF = 8.5
export const phoneColumns = (width: number, gap: number, rem: number): 1 | 2 => ((width - gap) / 2 >= PHONE_HALF * rem ? 2 : 1)
/** What the grid is told: a phone's two narrow sizes share one number of columns. */
export const gridColumns = (phone: 1 | 2 | null) => (phone ? { ...GRID_COLUMNS, xs: phone, xxs: phone } : GRID_COLUMNS)

/**
 * Scale missing desktop layouts; never replace an explicitly saved breakpoint.
 * With `phone` (a screen under 768 px, where nobody edits), the narrow layouts always
 * follow the computer layout's reading order, top to bottom then left to right, and give
 * each panel at least its kind's `PHONE_MIN_ROWS`. With two columns, gauges and single
 * figures that follow each other stand two to a row, as tall as the taller one; one left
 * over takes the full width, as every other panel does. Wider screens never get any of it,
 * even when their grid is one column, so computer layouts do not change.
 */
export function responsiveLayouts(
  layouts: DashboardLayout,
  phone?: {
    widgets: PhoneWidget[]
    columns: 1 | 2
    /** The phone's text size over the usual one. */
    text?: number
  },
): DashboardLayout {
  const result = cleanLayouts(layouts)
  const primary = result.lg ? "lg" : Object.keys(result)[0]
  const original = result[primary] ?? []
  const originalCols = GRID_COLUMNS[primary] ?? 12
  const shown = new Map(phone?.widgets.map((widget) => [widget.id, widget]))
  const minimum = (id: string) => {
    const widget = shown.get(id)
    if (!widget) return 1
    const board = widget.type === "state_history" && widget.config ? phoneBoardRows(widget.config) : 0
    return Math.min(MAX_ROWS, board || PHONE_MIN_ROWS[widget.type] || 1)
  }
  // Larger text needs taller panels: figures grow with it, charts and maps less so.
  const taller = (item: { i: string }) => Math.min(["gauge", "status"].includes(shown.get(item.i)?.type ?? "") ? 2 : 1.5, Math.max(1, phone?.text ?? 1))
  const columns = gridColumns(phone?.columns ?? null)
  const reading = () => [...original].sort((a, b) => a.y - b.y || a.x - b.x)
  const half = (item?: { i: string }) => phone?.columns === 2 && item && shown.has(item.i) && readsAtHalf(shown.get(item.i)!)
  for (const [key, cols] of Object.entries(GRID_COLUMNS)) {
    if (phone && cols === 1 && key !== primary) {
      const items = reading()
      const placed: typeof items = []
      let row = 0
      for (let at = 0; at < items.length; ) {
        const pair = half(items[at]) && half(items[at + 1]) ? items.slice(at, at + 2) : [items[at]]
        const h = Math.min(MAX_ROWS, Math.max(...pair.map((item) => Math.ceil(taller(item) * Math.max(item.h, minimum(item.i))))))
        pair.forEach((item, x) => placed.push({ ...item, x, y: row, w: phone.columns / pair.length, h }))
        row += h
        at += pair.length
      }
      result[key] = placed
      continue
    }
    if (result[key]) continue
    let row = 0
    result[key] = reading().map((item) => {
      if (cols === 1) {
        const value = { ...item, x: 0, y: row, w: 1 }
        row += item.h
        return value
      }
      const width = Math.max(1, Math.floor((item.w * cols) / originalCols))
      return {
        ...item,
        w: width,
        x: Math.min(cols - width, Math.floor((item.x * cols) / originalCols)),
      }
    })
  }
  return compactLayouts(result, columns)
}
export function appendLayout(
  layouts: DashboardLayout,
  panel: Pick<DashboardWidget, "id"> & Partial<Pick<DashboardWidget, "config">>,
  placement: "available" | "bottom" = "available",
): DashboardLayout {
  const { id } = panel
  const size = newPanelSize(panel)
  const entries = Object.keys(layouts).length
    ? Object.entries(layouts)
    : [["lg", []] as const]
  return Object.fromEntries(
    entries.map(([key, items]) => {
      const existing = items ?? []
      const cols = GRID_COLUMNS[key] ?? 12
      const w = Math.max(1, Math.floor((cols * size.w) / GRID_COLUMNS.lg)),
        h = size.h
      if (placement === "bottom") {
        // Under the lowest panel, so the grid's upward compaction keeps it at the bottom.
        const lowest = [...existing].sort((a, b) => b.y + b.h - (a.y + a.h))[0]
        const y = lowest ? lowest.y + lowest.h : 0
        const x = lowest ? Math.min(lowest.x, cols - w) : 0
        return [key, [...existing, { i: id, x, y, w, h }]]
      }
      const rows = [
        ...new Set([0, ...existing.map((item) => item.y + item.h)]),
      ].sort((a, b) => a - b)
      for (const y of rows)
        for (let x = 0; x <= cols - w; x++) {
          if (
            !existing.some(
              (item) =>
                x < item.x + item.w &&
                x + w > item.x &&
                y < item.y + item.h &&
                y + h > item.y,
            )
          ) {
            return [key, [...existing, { i: id, x, y, w, h }]]
          }
        }
      return [key, existing]
    }),
  )
}

/* ------------------------------------------------ panels from the assistant */

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)
const merged = (was: object, now: object, theirs: object): Record<string, unknown> => {
  const [before, after, current] = [was, now, theirs] as Record<string, unknown>[]
  const out = { ...current }
  for (const key of new Set([...Object.keys(before), ...Object.keys(after)])) {
    if (same(before[key], after[key])) continue
    if (after[key] === undefined) delete out[key]
    else out[key] = structuredClone(after[key])
  }
  return out
}

/**
 * The dashboard with the assistant's panels (spec 045 US5). They were made from the saved
 * dashboard, so of a changed panel only what differs from it is taken: the rest stays as the
 * person has it now. New panels go in the first gap.
 */
export function takePanels<T extends Pick<Dashboard, "widgets" | "layouts">>(current: T, { widgets, before, removed }: AssistantPanelChanges): T {
  const gone = new Set(removed ?? [])
  const kept = current.widgets
    .filter((widget) => !gone.has(widget.id))
    .map((widget) => {
      const now = widgets.find((one) => one.id === widget.id)
      const was = before?.find((one) => one.id === widget.id)
      if (!now) return widget
      if (!was || now.type !== was.type || now.type !== widget.type) return structuredClone(now)
      const { config, ...rest } = now
      return { ...merged({ ...was, config: null }, { ...rest, config: null }, widget), config: merged(was.config, config, widget.config) } as unknown as DashboardWidget
    })
  const added = widgets.filter((widget) => !kept.some((one) => one.id === widget.id))
  const layouts = Object.fromEntries(Object.entries(current.layouts).map(([key, items]) => [key, items?.filter((item) => !gone.has(item.i))]))
  return { ...current, widgets: [...kept, ...structuredClone(added)], layouts: added.reduce<DashboardLayout>((all, widget) => appendLayout(all, widget), layouts) }
}

/** The same panels as they were in `before`, with everything done to the others since. */
export function giveBackPanels<T extends Pick<Dashboard, "widgets" | "layouts">>(current: T, before: T, { widgets, removed }: AssistantPanelChanges): T {
  const ids = new Set([...widgets.map((widget) => widget.id), ...(removed ?? [])])
  const were = before.widgets.filter((widget) => ids.has(widget.id))
  const left = current.widgets.filter((widget) => !ids.has(widget.id) || were.some((one) => one.id === widget.id))
  const back = were.filter((widget) => !left.some((one) => one.id === widget.id))
  return {
    ...current,
    widgets: [...left.map((widget) => were.find((one) => one.id === widget.id) ?? widget), ...back],
    layouts: Object.fromEntries(
      Object.entries(current.layouts).map(([key, items]) => {
        const stay = (items ?? []).filter((item) => left.some((widget) => widget.id === item.i))
        return [key, [...stay, ...(before.layouts[key] ?? []).filter((item) => back.some((widget) => widget.id === item.i))]]
      }),
    ),
  }
}
