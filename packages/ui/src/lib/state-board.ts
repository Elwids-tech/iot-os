/**
 * What a board or a wall of states says of one thing: it runs, it does not, or nobody knows.
 * `unknown` is never one of the other two.
 */
export type BoardState = "running" | "stopped" | "unknown"

/** The room a wall has, in pixels. */
export type WallBox = { width: number; height: number }

/**
 * Every text size of a board in rows, in rem, in one place. `line` is the least height of a row.
 */
export const BOARD_TEXT = {
  normal: { headline: 1.75, name: 0.8125, figure: 0.875, unit: 0.75, strip: 1, line: 2.0625 },
  large: { headline: 2.25, name: 1, figure: 1.125, unit: 0.875, strip: 1.25, line: 2.625 },
} as const
export type BoardTextSize = keyof typeof BOARD_TEXT

/** The tile the wall's sizes are drawn for, in pixels: a third of a 1920 × 1080 screen each way. */
export const WALL_TILE = { width: 604, height: 296 } as const
const WALL_GAP = 16

/**
 * Every size of a wall, in pixels of `WALL_TILE`, in one place. `stopped` is larger than
 * `running`, because that is where somebody has to go. All text is at least 40, so that nine
 * tiles have no text under 36 pixels on a 1920 × 1080 screen (`wallFit` scales them).
 */
export const WALL_TEXT = {
  normal: { count: 60, note: 42, name: 48, word: 42, running: 88, stopped: 132, unit: 0.48, mark: 32, bar: 26, padding: 24 },
  large: { count: 72, note: 48, name: 54, word: 48, running: 112, stopped: 158, unit: 0.42, mark: 38, bar: 26, padding: 18 },
} as const
export type WallTextSize = keyof typeof WALL_TEXT

/** A tile smaller than this share of `WALL_TILE` cannot be read, so the wall scrolls instead. */
const LEAST = 0.3
/** How large tiles are when they scroll. */
const SCROLLING = 0.42

/** How `count` tiles stand in a box: the columns that make them largest. Without a box, the design's own size. */
export function wallFit(box: WallBox | null, count: number, size: WallTextSize = "normal") {
  if (!box || !count) return { columns: Math.min(3, Math.max(1, count)), scale: 1, header: 1, scrolls: false }
  const text = WALL_TEXT[size]
  let best = { columns: 1, scale: 0 }
  for (let columns = 1; columns <= count; columns++) {
    const rows = Math.ceil(count / columns)
    // The header and the gaps grow with the tiles, so their share is solved for with them.
    const wide = box.width / (columns * WALL_TILE.width + (columns - 1) * WALL_GAP)
    const high = box.height / (rows * WALL_TILE.height + rows * WALL_GAP + text.count * 1.15)
    const scale = Math.min(wide, high)
    if (scale > best.scale + 0.001) best = { columns, scale }
  }
  if (best.scale >= LEAST) return { ...best, header: Math.min(best.scale, box.width / 1100), scrolls: false }
  const columns = Math.max(1, Math.floor(box.width / (WALL_TILE.width * LEAST)))
  const scale = Math.min(SCROLLING, box.width / (columns * WALL_TILE.width + (columns - 1) * WALL_GAP))
  return { columns, scale, header: Math.min(scale, box.width / 1100), scrolls: true }
}
export const wallGap = (scale: number) => Math.max(6, WALL_GAP * scale)

/** A length of time in parts, so its units can be written small: 7 h 05, 12 min, 3 d 4 h. */
export type SpanPart = { value: string; unit?: string }
export function spanParts(milliseconds: number): SpanPart[] {
  const minutes = Math.floor(Math.max(0, milliseconds) / 60_000)
  if (minutes < 1) return [{ value: "<1", unit: "min" }]
  if (minutes < 60) return [{ value: String(minutes), unit: "min" }]
  const hours = Math.floor(minutes / 60)
  if (hours < 48) return [{ value: String(hours), unit: "h" }, { value: String(minutes % 60).padStart(2, "0") }]
  const rest = hours % 24
  return [{ value: String(Math.floor(hours / 24)), unit: "d" }, ...(rest ? [{ value: String(rest), unit: "h" }] : [])]
}
export const spanText = (parts: SpanPart[]) => parts.map(({ value, unit }) => (unit ? `${value} ${unit}` : value)).join(" ")

/** A share for reading, never rounded to all or nothing when it is not: 99.8 is ">99%". */
export function shareText(percent: number | null): string | null {
  if (percent === null) return null
  if (percent > 0 && percent < 1) return "<1%"
  if (percent > 99 && percent < 100) return ">99%"
  return `${Math.round(percent)}%`
}
