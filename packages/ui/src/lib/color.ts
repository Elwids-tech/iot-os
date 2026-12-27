/** A colour by hue (0 to 360), saturation and brightness (0 to 1), as a picker lays it out. */
export type Hsv = { h: number; s: number; v: number }

const HEX = /^#?([0-9a-f]{6})$/i

/** `#RRGGBB` from what a person typed, with or without its `#`; null when it is not a whole colour. */
export function normalizeHex(text: string): string | null {
  const digits = HEX.exec(text.trim())?.[1]
  return digits ? `#${digits.toUpperCase()}` : null
}

function channels(hex: string): [number, number, number] | null {
  const whole = normalizeHex(hex)
  if (!whole) return null
  return [1, 3, 5].map((at) => parseInt(whole.slice(at, at + 2), 16) / 255) as [number, number, number]
}

export function hexToHsv(hex: string): Hsv | null {
  const rgb = channels(hex)
  if (!rgb) return null
  const [r, g, b] = rgb
  const v = Math.max(r, g, b)
  const range = v - Math.min(r, g, b)
  let h = 0
  if (range > 0) {
    if (v === r) h = ((g - b) / range) % 6
    else if (v === g) h = (b - r) / range + 2
    else h = (r - g) / range + 4
  }
  return { h: (h * 60 + 360) % 360, s: v === 0 ? 0 : range / v, v }
}

export function hsvToHex({ h, s, v }: Hsv): string {
  const part = (n: number) => {
    const k = (n + h / 60) % 6
    const value = v - v * s * Math.max(0, Math.min(k, 4 - k, 1))
    return Math.round(value * 255).toString(16).padStart(2, "0")
  }
  return `#${part(5)}${part(3)}${part(1)}`.toUpperCase()
}

/** The ink that reads best on a colour, black or white: one of them is always 4.5:1 or better. */
export function inkOn(hex: string): string {
  const rgb = channels(hex)
  if (!rgb) return "#ffffff"
  const [r, g, b] = rgb.map((c) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4))
  const light = 0.2126 * r + 0.7152 * g + 0.0722 * b
  return (light + 0.05) / 0.05 > 1.05 / (light + 0.05) ? "#000000" : "#ffffff"
}

const HUES: [number, string][] = [
  [15, "red"],
  [42, "orange"],
  [68, "yellow"],
  [160, "green"],
  [192, "teal"],
  [255, "blue"],
  [290, "purple"],
  [345, "pink"],
  [361, "red"],
]

/** A plain name for a colour, for people who hear the picker instead of seeing it. */
export function colorName({ h, s, v }: Hsv): string {
  if (v < 0.12) return "black"
  if (s < 0.1) return v > 0.93 ? "white" : v > 0.6 ? "light grey" : v > 0.3 ? "grey" : "dark grey"
  const hue = HUES.find(([to]) => h < to)![1]
  if (hue === "orange" && v < 0.6) return "brown"
  return v < 0.45 ? `dark ${hue}` : s < 0.45 ? `pale ${hue}` : hue
}
