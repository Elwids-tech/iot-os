// The wordmark exactly as the page shows it, drawn into a canvas: the company's logo
// image where there is one, otherwise the name's letters in the wordmark font. The
// scene builds everything from this one picture (the solid it turns, the particles
// that form it), so the animation lands on the page's own wordmark pixel for pixel.
import type { Palette, RGB } from './colors'
import { drawText } from './sample'

export interface MarkPoint {
  /** CSS pixels from the mark's top-left corner. */
  x: number
  y: number
  color: RGB
}

export interface Mark {
  canvas: HTMLCanvasElement
  /** Where the canvas sits, in CSS pixels relative to the hero. */
  left: number
  top: number
  width: number
  height: number
  /** One horizontal span per letter, in CSS pixels from the mark's left edge. */
  spans: Array<{ from: number; to: number }>
}

const css = ([red, green, blue]: RGB) => `rgb(${Math.round(red * 255)} ${Math.round(green * 255)} ${Math.round(blue * 255)})`

function logoMark(logo: HTMLImageElement, origin: DOMRect, scale: number): Mark | null {
  if (!logo.complete || !logo.naturalWidth) return null
  // The image is fitted inside its box (object-fit: contain, centred).
  const box = logo.getBoundingClientRect()
  const fit = Math.min(box.width / logo.naturalWidth, box.height / logo.naturalHeight)
  const drawnWidth = logo.naturalWidth * fit
  const drawnHeight = logo.naturalHeight * fit
  if (drawnWidth < 1 || drawnHeight < 1) return null
  const canvas = document.createElement('canvas')
  canvas.width = Math.ceil(drawnWidth * scale)
  canvas.height = Math.ceil(drawnHeight * scale)
  const context = canvas.getContext('2d', { willReadFrequently: true })
  if (!context) return null
  context.imageSmoothingQuality = 'high'
  context.drawImage(logo, 0, 0, drawnWidth * scale, drawnHeight * scale)
  const edges = (logo.dataset.logoSplits ?? '')
    .split(',')
    .map(Number)
    .filter((value) => value > 0 && value < 1)
  const stops = [0, ...edges, 1]
  return {
    canvas,
    left: box.left + (box.width - drawnWidth) / 2 - origin.left,
    top: box.top + (box.height - drawnHeight) / 2 - origin.top,
    width: canvas.width / scale,
    height: canvas.height / scale,
    spans: stops.slice(1).map((stop, index) => ({ from: stops[index] * drawnWidth, to: stop * drawnWidth })),
  }
}

function textMark(wordmark: HTMLElement, letters: HTMLElement[], origin: DOMRect, palette: Palette, scale: number): Mark | null {
  const elements = letters.length ? letters : [wordmark]
  const rects = elements.map((element) => element.getBoundingClientRect())
  const left = Math.min(...rects.map((rect) => rect.left))
  const top = Math.min(...rects.map((rect) => rect.top))
  const right = Math.max(...rects.map((rect) => rect.right))
  const bottom = Math.max(...rects.map((rect) => rect.bottom))
  if (right - left < 1 || bottom - top < 1) return null
  const canvas = document.createElement('canvas')
  canvas.width = Math.ceil((right - left) * scale)
  canvas.height = Math.ceil((bottom - top) * scale)
  const context = canvas.getContext('2d', { willReadFrequently: true })
  if (!context) return null
  context.scale(scale, scale)
  // The same gradient the page paints across the heading's box.
  const box = wordmark.getBoundingClientRect()
  const fill = context.createLinearGradient(box.left - left, 0, box.right - left, 0)
  fill.addColorStop(0, css(palette.from))
  fill.addColorStop(0.55, css(palette.mid))
  fill.addColorStop(1, css(palette.to))
  context.fillStyle = fill
  elements.forEach((element, index) => drawText(context, element, rects[index].left - left, rects[index].top - top))
  return {
    canvas,
    left: left - origin.left,
    top: top - origin.top,
    width: canvas.width / scale,
    height: canvas.height / scale,
    spans: rects.map((rect) => ({ from: rect.left - left, to: rect.right - left })),
  }
}

export function buildMark(
  wordmark: HTMLElement,
  letters: HTMLElement[],
  origin: DOMRect,
  palette: Palette,
  scale: number,
): Mark | null {
  const logo = wordmark.querySelector<HTMLImageElement>('[data-logo]')
  return (logo && logoMark(logo, origin, scale)) || textMark(wordmark, letters, origin, palette, scale)
}

/**
 * Returns the mark's opaque pixels, one every `step` CSS pixels, grouped by the letter
 * span they fall in (one group when `grouped` is false).
 */
export function sampleMark(mark: Mark, step: number, grouped: boolean): MarkPoint[][] {
  const context = mark.canvas.getContext('2d', { willReadFrequently: true })
  const groups: MarkPoint[][] = grouped ? mark.spans.map(() => []) : [[]]
  if (!context) return groups
  const { width, height } = mark.canvas
  const scale = width / mark.width
  const stride = Math.max(1, Math.round(step * scale))
  const pixels = context.getImageData(0, 0, width, height).data
  for (let y = 0; y < height; y += stride) {
    for (let x = 0; x < width; x += stride) {
      const offset = (y * width + x) * 4
      if (pixels[offset + 3] <= 140) continue
      const point: MarkPoint = {
        x: x / scale,
        y: y / scale,
        color: [pixels[offset] / 255, pixels[offset + 1] / 255, pixels[offset + 2] / 255],
      }
      const span = grouped ? mark.spans.findIndex((candidate) => point.x >= candidate.from && point.x < candidate.to) : 0
      groups[span < 0 ? groups.length - 1 : span].push(point)
    }
  }
  return groups
}
