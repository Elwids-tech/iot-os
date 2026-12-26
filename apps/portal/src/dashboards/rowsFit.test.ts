import { describe, expect, it } from "vitest"
import { rowsFit, ROWS_TEXT } from "@iot-os/ui/lib/rows-card"

describe("the size of a card in rows", () => {
  it("takes the full layout until there is a box, and the small one in a low panel", () => {
    expect(rowsFit(null, "1,000")).toMatchObject({ layout: "full", names: true, tight: false, lead: ROWS_TEXT.full.lead[0] })
    expect(rowsFit({ width: 270, height: 110 }, "100")).toMatchObject({ layout: "small", names: false })
  })
  it("draws closer together at the size a new card has, and closer still on a phone", () => {
    expect(rowsFit({ width: 373, height: 256 }, "100")).toMatchObject({ layout: "full", tight: true, tightest: false })
    expect(rowsFit({ width: 332, height: 245 }, "100")).toMatchObject({ tight: true, tightest: true })
    expect(rowsFit({ width: 373, height: 400 }, "100").tight).toBe(false)
  })
  it("drops the row names, then the size of the figures, as the card gets narrower", () => {
    expect(rowsFit({ width: 221, height: 256 }, "1,000", "A")).toMatchObject({ names: false, lead: ROWS_TEXT.full.lead[1] })
    expect(rowsFit({ width: 200, height: 256 }, "1,000.25").lead).toBe(ROWS_TEXT.full.lead[2])
  })
  it("gives fewer columns larger figures", () => {
    expect(rowsFit({ width: 200, height: 256 }, "1,000.25", "A", 1).lead).toBe(ROWS_TEXT.full.lead[0])
  })
})
