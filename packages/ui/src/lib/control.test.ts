import { describe, expect, it } from "vitest"

import { barShare, barStep, barValue, controlNumber, stepValue } from "./control"

describe("stepValue", () => {
  it("moves along the steps that start at the lowest value, and stops at the limits", () => {
    const range = { min: 16, max: 28, step: 0.5 }
    expect(stepValue(21.5, 1, range)).toBe(22)
    expect(stepValue(21.3, 1, range)).toBe(21.5)
    expect(stepValue(21.3, -1, range)).toBe(21)
    expect(stepValue(28, 1, range)).toBe(28)
    expect(stepValue(16.2, -1, range)).toBe(16)
  })
  it("adds no stray decimals", () => {
    expect(stepValue(0.2, 1, { step: 0.1 })).toBe(0.3)
    expect(stepValue(0.7, -1, { step: 0.1 })).toBe(0.6)
  })
  it("moves by 1 without a step and keeps the reading's decimals", () => {
    expect(stepValue(21.53, 1, {})).toBe(22.53)
    expect(stepValue(-1, 1, {})).toBe(0)
  })
  it("starts at the lowest value when there is none yet", () => {
    expect(stepValue(null, 1, { min: 16 })).toBe(16)
    expect(stepValue(null, -1, {})).toBe(0)
    expect(stepValue(null, 1, { min: -10, max: -5 })).toBe(-10)
  })
})

describe("bars", () => {
  it("reach both ends and only stop on a step", () => {
    const range = { min: 5, max: 98, step: 10 }
    expect(barValue(0, range)).toBe(5)
    expect(barValue(0.5, range)).toBe(55)
    expect(barValue(1, range)).toBe(95)
    expect(barValue(1, { min: 0, max: 100, step: 1 })).toBe(100)
  })
  it("choose a step of about a hundredth when the profile names none", () => {
    expect(barStep({ min: 0, max: 100 })).toBe(1)
    expect(barStep({ min: 0, max: 1 })).toBe(0.01)
    expect(barValue(0.333, { min: 0, max: 1 })).toBe(0.33)
  })
  it("place a value past its limits at the end", () => {
    expect(barShare(120, { min: 0, max: 100 })).toBe(1)
    expect(barShare(-5, { min: 0, max: 100 })).toBe(0)
  })
})

it("writes a number so it can be typed over", () => {
  expect(controlNumber(21.123456789)).toBe("21.123457")
  expect(controlNumber(1500)).toBe("1500")
})
