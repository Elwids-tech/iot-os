// Helpers for turning the wordmark into points: drawing a heading's text, and choosing points.

/**
 * Draws `element`'s text into `context` in the element's own font, with the element's
 * top-left corner at (`left`, `top`), in the context's current fill.
 */
export function drawText(context: CanvasRenderingContext2D, element: HTMLElement, left: number, top: number): void {
  const style = getComputedStyle(element)
  context.font = `${style.fontStyle} ${style.fontWeight} ${style.fontSize} ${style.fontFamily}`
  context.textBaseline = 'alphabetic'
  context.textAlign = 'left'
  const text = element.textContent ?? ''
  const metrics = context.measureText(text)
  const ascent = metrics.fontBoundingBoxAscent || metrics.actualBoundingBoxAscent
  const descent = metrics.fontBoundingBoxDescent || metrics.actualBoundingBoxDescent
  // The inline box centres the font's content area in the line, so the baseline sits
  // half the leading below the top plus the ascent.
  const baseline = (element.getBoundingClientRect().height - (ascent + descent)) / 2 + ascent
  context.fillText(text, left, top + baseline)
}

/** Returns `count` points drawn from `points`, cycling through a shuffled copy. */
export function pick<T>(points: T[], count: number, random: () => number): T[] {
  if (!points.length) return []
  const shuffled = [...points]
  for (let index = shuffled.length - 1; index > 0; index -= 1) {
    const other = Math.floor(random() * (index + 1))
    ;[shuffled[index], shuffled[other]] = [shuffled[other], shuffled[index]]
  }
  return Array.from({ length: count }, (_, index) => shuffled[index % shuffled.length])
}
