import { describe, expect, it } from "vitest"

import { colorName, hexToHsv, hsvToHex, inkOn, normalizeHex } from "./color"

const contrast = (a: string, b: string) => {
  const light = (hex: string) => {
    const [r, g, bl] = [1, 3, 5]
      .map((at) => parseInt(hex.slice(at, at + 2), 16) / 255)
      .map((c) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4))
    return 0.2126 * r + 0.7152 * g + 0.0722 * bl
  }
  const [x, y] = [light(a), light(b)]
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05)
}

describe("colours of the picker", () => {
  it("takes a typed colour with or without its #, and nothing shorter", () => {
    expect(normalizeHex(" 2f80ed ")).toBe("#2F80ED")
    expect(normalizeHex("#2F80ED")).toBe("#2F80ED")
    expect(normalizeHex("#2F8")).toBeNull()
    expect(normalizeHex("")).toBeNull()
  })

  it("comes back to the same colour through hue, saturation and brightness", () => {
    for (const hex of ["#000000", "#FFFFFF", "#2F80ED", "#E8710A", "#010203", "#FE00FF", "#7F7F80", "#34C759"])
      expect(hsvToHex(hexToHsv(hex)!)).toBe(hex)
  })

  it("writes on any colour at 4.5:1 or better", () => {
    for (let r = 0; r < 256; r += 51)
      for (let g = 0; g < 256; g += 51)
        for (let b = 0; b < 256; b += 51) {
          const hex = `#${[r, g, b].map((c) => c.toString(16).padStart(2, "0")).join("")}`
          expect(contrast(hex, inkOn(hex)), hex).toBeGreaterThanOrEqual(4.5)
        }
  })

  it("names colours in plain words", () => {
    const name = (hex: string) => colorName(hexToHsv(hex)!)
    expect(name("#2F80ED")).toBe("blue")
    expect(name("#E8710A")).toBe("orange")
    expect(name("#FFD6A1")).toBe("pale orange")
    expect(name("#5A2D00")).toBe("brown")
    expect(name("#FF0033")).toBe("red")
    expect(name("#102040")).toBe("dark blue")
    expect(name("#FFFFFF")).toBe("white")
    expect(name("#000000")).toBe("black")
    expect(name("#808080")).toBe("grey")
  })
})
