import { describe, expect, it } from "vitest"
import { muteLabel, muteTimes } from "./alert-mute"

describe("muteLabel", () => {
  const now = new Date(2026, 11, 24, 14, 0)
  it("gives the time of a mute that ends today", () => {
    expect(muteLabel(new Date(2026, 11, 24, 15, 5).toISOString(), undefined, now)).toBe("Alert muted until 15:05")
  })
  it("adds the day of one that ends later", () => {
    const label = muteLabel(new Date(2026, 11, 25, 9, 30).toISOString(), undefined, now)
    expect(label).toContain("09:30")
    expect(label).toContain("25")
  })
  it("gives no time for one that lasts until somebody unmutes", () => {
    expect(muteLabel(null)).toBe("Alert muted")
    expect(muteLabel(null, "Muted")).toBe("Muted")
  })
})

it("offers one choice without an end", () => {
  expect(muteTimes.filter((time) => time.minutes === undefined)).toHaveLength(1)
})
