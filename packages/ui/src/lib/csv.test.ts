import { describe, expect, it } from "vitest"
import { csvCell } from "./csv"

describe("csvCell", () => {
  it("keeps text a spreadsheet would run as a formula as text", () => {
    for (const text of ["=1+1", "+cmd", "-2+3", "@SUM(A1)", "\t=1", "\r=1", '=HYPERLINK("https://example.com","x")'])
      expect(csvCell(text).replace(/^"/, "")).toMatch(/^'/)
  })

  it("keeps numbers numbers, negative readings included", () => {
    expect(csvCell(-114.012333)).toBe("-114.012333")
    expect(csvCell("-12.5")).toBe("-12.5")
    expect(csvCell("+3")).toBe("+3")
    expect(csvCell("-1.2e-7")).toBe("-1.2e-7")
    expect(csvCell(0)).toBe("0")
  })

  it("quotes separators, quotes and line breaks, and leaves the rest alone", () => {
    expect(csvCell("Pump 1")).toBe("Pump 1")
    expect(csvCell("a,b")).toBe('"a,b"')
    expect(csvCell('say "hi"')).toBe('"say ""hi"""')
    expect(csvCell("one\rtwo")).toBe('"one\rtwo"')
    expect(csvCell(null)).toBe("")
    expect(csvCell(undefined)).toBe("")
  })
})
