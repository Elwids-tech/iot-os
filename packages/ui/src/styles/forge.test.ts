import { describe, expect, it } from "vitest"

import { forgeDarkPalettes, forgeLightPalettes } from "@iot-os/ui/components/forge-palette"

import css from "./tokens.css?raw"

/** The hex values a rule in tokens.css sets, by name without the dashes. */
function rule(selector: string): Record<string, string> {
  const start = css.indexOf(`\n${selector} {`)
  expect(start, `${selector} is in tokens.css`).toBeGreaterThan(-1)
  const body = css.slice(start, css.indexOf("\n}", start))
  return Object.fromEntries([...body.matchAll(/--([\w-]+):\s*(#[0-9a-f]{6});/g)].map((m) => [m[1], m[2]]))
}

const channels = (hex: string) => [1, 3, 5].map((at) => parseInt(hex.slice(at, at + 2), 16))
const mix = (over: string, under: string, share: number) =>
  "#" +
  channels(over)
    .map((value, index) => Math.round(value * share + channels(under)[index] * (1 - share)).toString(16).padStart(2, "0"))
    .join("")
function luminance(hex: string) {
  const [r, g, b] = channels(hex).map((value) => {
    const part = value / 255
    return part <= 0.04045 ? part / 12.92 : ((part + 0.055) / 1.055) ** 2.4
  })
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}
function contrast(a: string, b: string) {
  const [light, dark] = [luminance(a), luminance(b)].sort((x, y) => y - x)
  return (light + 0.05) / (dark + 0.05)
}

const light = rule('[data-skin="forge"]')
const dark = { ...light, ...rule('.dark[data-skin="forge"]') }
const colours: Record<string, Record<string, string>> = {
  mist: light,
  white: { ...light, ...rule('[data-skin="forge"][data-forge-light="white"]:not(.dark)') },
  graphite: dark,
  slate: { ...dark, ...rule('.dark[data-skin="forge"][data-forge-dark="slate"]') },
  black: { ...dark, ...rule('.dark[data-skin="forge"][data-forge-dark="black"]') },
}

describe("Forge corners", () => {
  const body = css.slice(css.indexOf('\n[data-skin="forge"] {'), css.indexOf("\n}", css.indexOf('\n[data-skin="forge"] {')))
  const value = (name: string) => body.match(new RegExp(`--${name}: ([^;]+);`))?.[1]

  it("gives every control one corner, and rounds a box between it and its card", () => {
    expect(css).toContain("  --radius: 4px;")
    expect(value("radius"), "controls keep the kit's 4 px").toBeUndefined()
    expect(value("corner-sm")).toBe("var(--radius)")
    expect(value("corner-md")).toBe("var(--radius)")
    expect(value("box-radius")).toBe("6px")
    expect(value("panel-radius")).toBe("10px")
    expect(value("widget-radius")).toBe("10px")
  })
})

describe("Forge palettes (ADR-066)", () => {
  it("has colours for every palette offered", () => {
    expect(Object.keys(colours).sort()).toEqual([...forgeDarkPalettes, ...forgeLightPalettes].map((item) => item.value).sort())
  })

  for (const [name, c] of Object.entries(colours)) {
    it(`${name}: text reads at 4.5:1 or better on every surface`, () => {
      const selected = mix(c.brand, c["f-bg"], 0.16)
      for (const surface of [c["f-bg"], c["f-card"], c["f-sunken"], c["f-raised"], c["f-hover"], selected])
        for (const text of ["f-text", "f-muted"])
          expect(contrast(c[text], surface), `${text} on ${surface}`).toBeGreaterThanOrEqual(4.5)
      for (const surface of [c["f-bg"], c["f-card"], c["f-sunken"], c["f-raised"]])
        for (const text of ["brand", "success", "warning", "info", "destructive"])
          expect(contrast(c[text], surface), `${text} on ${surface}`).toBeGreaterThanOrEqual(4.5)
      // Destructive buttons and badges stand on a tint of their own colour, stronger in dark.
      const share = forgeDarkPalettes.some((palette) => palette.value === name) ? 0.2 : 0.1
      for (const surface of [c["f-bg"], c["f-card"], c["f-sunken"], c["f-raised"]])
        expect(contrast(c.destructive, mix(c.destructive, surface, share)), `destructive on its tint over ${surface}`).toBeGreaterThanOrEqual(4.5)
      expect(contrast(c["brand-ink"], c.brand), "text on the primary action").toBeGreaterThanOrEqual(4.5)
    })

    it(`${name}: field borders stand out at 3:1 or better`, () => {
      for (const surface of [c["f-bg"], c["f-card"], c["f-raised"], c["f-field"]])
        expect(contrast(c["f-field-line"], surface), surface).toBeGreaterThanOrEqual(3)
    })
  }
})
