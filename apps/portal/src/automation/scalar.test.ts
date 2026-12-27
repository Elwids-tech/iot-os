import { describe, expect, it } from "vitest"
import { rewritesText } from "./scalar"

/** What the field shows after typing `text` one key at a time, as the component drives it. */
function typed(text: string) {
  let raw = ""
  for (const key of text) {
    raw += key
    let value: unknown
    try { value = JSON.parse(raw) } catch { value = undefined }
    if (rewritesText(raw, value)) raw = JSON.stringify(value)
  }
  return raw
}

describe("a scenario value field", () => {
  it("keeps what is typed", () => {
    for (const text of ["1.05", "-0.5", "1e3", "true", '"on"']) expect(typed(text)).toBe(text)
  })
  it("follows a value changed from outside", () => {
    expect(rewritesText("1", 2)).toBe(true)
    expect(rewritesText("tru", false)).toBe(true)
    expect(rewritesText("1", undefined)).toBe(false)
  })
})
