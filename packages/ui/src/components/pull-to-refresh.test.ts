import { expect, it } from "vitest"
import { pulled } from "./pull-to-refresh"

it("follows a pull at half its speed, and never past its end", () => {
  expect(pulled(-20)).toBe(0)
  expect(pulled(0)).toBe(0)
  expect(pulled(20)).toBeGreaterThan(8)
  expect(pulled(20)).toBeLessThan(11)
  // A thumb's pull of 220 px is enough to refresh; a small one of 100 px is not.
  expect(pulled(220)).toBeGreaterThan(64)
  expect(pulled(100)).toBeLessThan(64)
  expect(pulled(5000)).toBeLessThanOrEqual(96)
})
