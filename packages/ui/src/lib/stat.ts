/** Value sizes in px. Neighbouring panels match because every Stat steps through the same ones. */
export const STAT_SIZES = [20, 28, 36, 56] as const
/** Automatic also uses these on a large panel, so a wall screen reads from across a room. */
const WALL_SIZES = [80, 112] as const

export type StatBox = { width: number; height: number }
export type StatWant = {
  /** The widest value of the panel with its unit, in ems of its own size (statEms). */
  ems: number
  /** A chosen size; none picks the largest that fits. */
  size?: (typeof STAT_SIZES)[number]
  /** The value sits beside its name instead of under it. */
  side?: boolean
  /** A second line under the name. */
  device?: boolean
  detail?: boolean
  trend?: boolean
  /** A wide, short tile may draw its trend beside the value; the longest name's characters. */
  beside?: { nameLength: number }
}
export type StatFit = {
  size: number
  detail: boolean
  trend: { place: "below"; height: number } | { place: "beside"; left: number } | null
}

/**
 * Columns for `count` equal tiles: as few rows as the narrowest tile allows, filled as
 * evenly as they go, so four tiles that do not fit in one row make two and two.
 */
export function statColumns(count: number, width: number, least = 144, gap = 8) {
  const most = Math.max(1, Math.floor((width + gap) / (least + gap)))
  return Math.max(1, Math.ceil(count / Math.ceil(count / most)))
}

// The tile's own measures, in px: its padding with its border, and a line of text-meta with its gap.
const PAD_X = 11
const PAD_TOP = 9
const PAD_BOTTOM = 7
const LINE = 16
const GAP = 2
const LEADING = 1.15
const TREND_MIN = 24

/**
 * What fits in one tile of a Stat panel. Every tile of a panel has the same box and is given
 * the same widest value, so they all get one size. As a tile shrinks it drops the trend
 * first, then the line under the value; the name and the value always stay.
 */
export function statFit(box: StatBox, want: StatWant): StatFit {
  const room = (box.width - 2 * PAD_X) * (want.side ? 0.55 : 1)
  const smallest = STAT_SIZES[0]
  const text = (size: number, detail: boolean) => {
    const beside = LINE + (want.device ? LINE : 0) + (detail ? GAP + LINE : 0)
    const value = size * LEADING
    return PAD_TOP + PAD_BOTTOM + (want.side ? Math.max(beside, value) : beside + GAP + value)
  }
  const automatic: number[] = [...STAT_SIZES, ...WALL_SIZES].filter((size) => size < 56 || box.height >= size * 3.2)
  const sizes = (want.size ? STAT_SIZES.filter((size) => size <= want.size!) : automatic)
    .filter((size) => size === smallest || size * want.ems <= room)
    .sort((a, b) => b - a)
  const options = [
    ...(want.trend ? [{ detail: Boolean(want.detail), trend: true }] : []),
    ...(want.detail ? [{ detail: true, trend: false }] : []),
    { detail: false, trend: false },
  ]
  const fits = (size: number, option: (typeof options)[number]) =>
    text(size, option.detail) + (option.trend ? TREND_MIN : 0) <= box.height
  const finish = (size: number, option: (typeof options)[number]): StatFit => {
    const left = box.height - text(size, option.detail)
    if (option.trend)
      return {
        size,
        detail: option.detail,
        trend: { place: "below", height: Math.floor(Math.min(left, Math.max(TREND_MIN, box.height * 0.42))) },
      }
    if (want.trend && want.beside && !want.side && box.width >= box.height * 2.2) {
      const start = Math.round(Math.max(size * want.ems, want.beside.nameLength * 6.6) + 2 * PAD_X)
      if (box.width - start >= 96) return { size, detail: option.detail, trend: { place: "beside", left: start } }
    }
    return { size, detail: option.detail, trend: null }
  }
  if (want.size) {
    // A chosen size comes first: parts are dropped before the value shrinks.
    for (const size of sizes) for (const option of options) if (fits(size, option)) return finish(size, option)
  } else {
    // Automatic keeps the value readable first, then as many parts as fit beside it.
    const readable = Math.min(28, sizes[0])
    for (const option of options) {
      const size = sizes.find((candidate) => fits(candidate, option))
      if (size !== undefined && size >= readable) return finish(size, option)
    }
  }
  return { size: smallest, detail: false, trend: null }
}

/** The width of a value and its unit, in ems of the value's size. Numbers are drawn in the mono face. */
export function statEms(value: string, word: boolean, unit: string, unitStyle: StatUnitStyle = "small") {
  const inline = unit && unitStyle !== "name" && unitStyle !== "hidden"
  const letters = inline ? [...unit].length : 0
  return [...value].length * (word ? 0.58 : 0.62) + (unitStyle === "full" ? letters * 0.64 + 0.12 * Math.sign(letters) : letters * 0.27 + 0.2 * Math.sign(letters))
}
export type StatUnitStyle = "small" | "full" | "raised" | "name" | "hidden"

export type TrendPoint = {
  /** Where the reading sits in the time range, 0 to 1. */
  x: number
  /** Null breaks the line: nothing was reported there. */
  y: number | null
}
export const TREND_BOX = { width: 300, height: 100 }

/**
 * A trend as SVG paths in TREND_BOX. The scale follows the readings, but never less than 3 %
 * of their size, so a value that barely moves draws nearly flat instead of as noise. A limit
 * joins the scale when it is near enough to leave the line readable; else it is left out.
 */
export function trendPaths(points: TrendPoint[], limit?: number | null) {
  const known = points.flatMap((point) => (point.y === null ? [] : [point.y]))
  if (known.length < 2) return null
  let low = Math.min(...known)
  let high = Math.max(...known)
  const least = Math.max(Math.abs(low), Math.abs(high)) * 0.03 || 1
  if (high - low < least) {
    const middle = (low + high) / 2
    low = middle - least / 2
    high = middle + least / 2
  }
  const reach = (high - low) * 2
  const drawn = typeof limit === "number" && limit >= low - reach && limit <= high + reach
  if (drawn) {
    low = Math.min(low, limit)
    high = Math.max(high, limit)
  }
  const y = (value: number) => (6 + (1 - (value - low) / (high - low)) * (TREND_BOX.height - 14)).toFixed(1)
  const x = (value: number) => (Math.min(1, Math.max(0, value)) * TREND_BOX.width).toFixed(1)
  const runs: { x: number; y: number }[][] = [[]]
  for (const point of points) {
    if (point.y === null) runs.push([])
    else runs[runs.length - 1].push({ x: point.x, y: point.y })
  }
  const lines = runs
    .filter((run) => run.length > 1)
    .map((run) => ({ from: x(run[0].x), to: x(run[run.length - 1].x), path: `M${run.map((p) => `${x(p.x)} ${y(p.y)}`).join("L")}` }))
  if (!lines.length) return null
  return {
    line: lines.map((run) => run.path).join(""),
    area: lines.map((run) => `${run.path}L${run.to} ${TREND_BOX.height}L${run.from} ${TREND_BOX.height}Z`).join(""),
    limit: drawn ? `M0 ${y(limit)}H${TREND_BOX.width}` : null,
  }
}
