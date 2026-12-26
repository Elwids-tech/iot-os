/** The size a card has inside its panel, in pixels. */
export type CardBox = { width: number; height: number }

/**
 * Every text size of a card in rows, in rem, in one place: a layout for a wall screen is one
 * more entry. `lead` lists what the first row under column names may use, largest first.
 */
export const ROWS_TEXT = {
  full: { headline: 1.75, lead: [1.25, 1, 0.8125], row: 0.9375, figure: 0.8125, plain: 1.125 },
  small: { headline: 1.375, lead: [0.875, 0.75], row: 0.8125, figure: 0.8125, plain: 1.125 },
} as const
export type RowsLayout = keyof typeof ROWS_TEXT

/** Under this height a card with a headline keeps only that, its first row and what is wrong. */
export const SMALL_BELOW = 200
/** Under this height the full card draws its parts closer together, so a warning still fits a new card. */
export const TIGHT_BELOW = 285
/** The same card on a phone, whose panel header is taller. */
export const TIGHTEST_BELOW = 252
/** The names of the rows stand in a column of their own from this width. */
export const NAMES_FROM = 250
export const NAME_COLUMN = 56
export const COLUMN_GAP = 10

/** How a card with `columns` is drawn at this size. `longest` is the longest value of its first row as text, without its unit. */
export function rowsFit(box: CardBox | null, longest: string, unit = "", columns = 3) {
  const layout: RowsLayout = box && box.height < SMALL_BELOW ? "small" : "full"
  const tight = layout === "full" && !!box && box.height < TIGHT_BELOW
  const names = layout === "full" && (!box || box.width >= NAMES_FROM)
  const column = box ? (box.width - (names ? NAME_COLUMN + COLUMN_GAP : 0) - (columns - 1) * COLUMN_GAP) / columns : Infinity
  // A figure of the mono face is 0.6 em wide; the unit is set in small text beside it.
  const width = (size: number) => longest.length * size * 16 * 0.6 + 4 + unit.length * 8
  const sizes: readonly number[] = ROWS_TEXT[layout].lead
  return { layout, names, tight, tightest: tight && box.height < TIGHTEST_BELOW, lead: sizes.find((size) => width(size) <= column) ?? sizes[sizes.length - 1] }
}
