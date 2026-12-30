import { describe, expect, it } from "vitest"
import type { AssistantReportChange, AssistantReportProposal } from "@iot-os/api-client"
import { pagesInWords, prepares, reportChangeInWords, reportWaits } from "./reportWords"

const pages = [
  { id: "p1", component: "figures", items: [] },
  { id: "p2", component: "comparison" },
  { id: "about", component: "about" },
]
const words = (text: string) => ({ message: { text, by: "assistant", based_on: null, unmatched: [] }, body: null })
const change = (changes: AssistantReportChange["changes"], more: object = {}) =>
  ({
    report: { uuid: "r-1", title: "Operations review" }, starts_on: "2026-11-01", ends_on: "2026-11-30", changes, left_out: [], sentences_left_out: [],
    document: { definition: { pages }, texts: { p1: words("Energy fell by 4%") }, calculation_uuid: "c-1" }, ...more,
  }) as unknown as AssistantReportChange
const texts = (...given: Parameters<typeof reportChangeInWords>) => reportChangeInWords(...given).map((line) => line.text)

describe("what a report's draft changes, in words", () => {
  it("says a page's words and settings in one line, with its number", () => {
    expect(
      texts(change([
        { change: "changed", what: "page", id: "p2", name: "comparison", fields: ["draw", "rows"] },
        { change: "changed", what: "words", id: "p2", name: "comparison", fields: ["message"] },
      ])),
    ).toEqual(["Change page 2, Comparison: kind of chart, rows, and message"])
  })

  it("adds a page once, although it has words too", () => {
    const added: AssistantReportChange["changes"] = [
      { change: "added", what: "page", id: "p1", name: "figures" },
      { change: "changed", what: "words", id: "p1", name: "figures", fields: ["message"] },
    ]
    expect(texts(change(added))).toEqual(["Add page 1, Key figures"])
    // Once saved, the report is not kept with the proposal.
    expect(texts(change(added, { document: undefined }), "did")).toEqual(["Added the page, Key figures"])
  })

  it("tells a new period of a report from other dates", () => {
    expect(texts(change([{ change: "added", what: "period" }]))).toEqual(["Prepare November 2026"])
    expect(texts(change([{ change: "added", what: "period" }]), "did")).toEqual(["Prepared November 2026"])
    expect(texts(change([{ change: "changed", what: "period" }]))).toEqual(["Cover November 2026"])
    expect(prepares(change([{ change: "added", what: "period" }]))).toBe(true)
    expect(prepares(change([{ change: "added", what: "period" }], { report: { uuid: null, title: "New" } }))).toBe(false)
  })

  it("names the period, the report's own parts, measures and groups", () => {
    expect(
      texts(change([
        { change: "changed", what: "period" },
        { change: "changed", what: "report", name: "Operations review", fields: ["audience", "comparison"] },
        { change: "changed", what: "report", name: "Operations review", fields: ["order of the pages"] },
        { change: "removed", what: "group", id: "g1", name: "Dryers" },
        { change: "changed", what: "measure", id: "m1", name: "Energy", fields: ["limit", "something_new"] },
      ])),
    ).toEqual([
      "Cover November 2026",
      "Change who it is for and the period it is compared with",
      "Change the order of the pages",
      "Remove the group Dryers",
      "Change the measure Energy: limit and settings",
    ])
  })

  it("lists the pages of a new report by their messages, without the one about the data", () => {
    expect(pagesInWords(change([]))).toEqual([{ key: "p1", text: "Energy fell by 4%" }, { key: "p2", text: "Comparison" }])
  })

  it("waits only while it can still be looked at and saved", () => {
    const proposal = (status: string, changes: unknown) => reportWaits({ status, changes } as AssistantReportProposal)
    expect(proposal("pending", change([]))).toBe(true)
    expect(proposal("applied", change([]))).toBe(false)
    expect(proposal("pending", [])).toBe(false)
  })
})
