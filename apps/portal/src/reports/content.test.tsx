import { readFileSync, readdirSync } from "node:fs"
import { renderToStaticMarkup } from "react-dom/server"
import { describe, expect, it, vi } from "vitest"
import type { ReportContent, ReportContentPage } from "@iot-os/api-client"
import { ReportPageView } from "./pages/ReportPageView"

// The charts draw on a page of a browser; what they are given is tested in packages/charts.
vi.mock("@iot-os/charts", async (original) => ({
  ...(await original<object>()),
  useChartTheme: () => ({ font: "sans-serif", series: [], muted: "#666", border: "#ccc", text: "#111", surface: "#fff", background: "#fff", foreground: "#111", grid: "#eee", color: () => "#257de0" }),
  EChart: ({ label }: { label: string }) => <div role="img" aria-label={label} />,
}))

const folder = new URL("../../../../contracts/reports/v1/fixtures/", import.meta.url)
const documents = readdirSync(folder)
  .filter((name) => name.endsWith(".json"))
  .map((name) => [name.replace(".json", ""), JSON.parse(readFileSync(new URL(name, folder), "utf8")) as ReportContent] as const)

const words = (html: string) =>
  html
    .replace(/<[^>]+>/g, " ")
    .replaceAll("&#x27;", "'")
    .replaceAll("&quot;", '"')
    .replaceAll("&lt;", "<")
    .replaceAll("&gt;", ">")
    .replaceAll("&amp;", "&")
    .replace(/\s+/g, " ")

const draw = (content: ReportContent, page: ReportContentPage, more: Partial<Parameters<typeof ReportPageView>[0]> = {}) =>
  renderToStaticMarkup(<ReportPageView content={content} page={page} number={content.pages.indexOf(page) + 1} total={content.pages.length} {...more} />)

/** Every text of a component that a reader must find on its page. */
function saidBy(page: ReportContentPage): (string | null | undefined)[] {
  switch (page.component) {
    case "figures":
      return page.figures.flatMap((one) => [one.label, one.text, one.compared_text, one.difference_text?.slice(1), one.target?.difference_text, one.target?.text, one.price, one.per_day?.text])
    case "comparison":
      return [
        page.comparison.shares?.whole_text,
        ...(page.comparison.shares?.parts.map((part) => part.text) ?? []),
        ...(page.comparison.shares?.others?.rows.map((row) => row.text) ?? []),
        ...(page.comparison.shares?.left_out ?? []),
        ...page.comparison.columns.map((column) => column.label),
        ...[...page.comparison.rows, ...(page.comparison.combined ? [page.comparison.combined] : [])].flatMap((row) => [row.name, ...row.cells.flatMap((cell) => [cell?.text, cell?.difference_text, cell?.target?.difference_text])]),
      ]
    case "trend":
      return [page.trend.label, page.trend.problem?.message, page.trend.problem ? null : page.trend.described]
    case "times":
      return [page.times.label, page.times.combined?.text, ...page.times.rows.flatMap((row) => [row.name, row.text, row.compared_text])]
    case "alerts":
      return [page.alerts.problem?.message, ...page.alerts.groups.flatMap((one) => [one.name, one.longest]), ...page.alerts.listed.flatMap((one) => [one.name, one.lasted_text])]
    case "actions":
      return [page.decision, ...page.actions.flatMap((one) => [one.what, one.who, one.note])]
    case "about":
      return [...page.notes.map((note) => note.message), ...page.coverage.flatMap((one) => [one.name, one.lowest_device]), ...page.devices.flatMap((one) => [one.device, one.reading])]
    default:
      return []
  }
}

describe.each(documents)("%s", (_, content) => {
  it.each(content.pages.map((page) => [`${page.component} ${page.id}`, page] as const))("%s says everything the document has", (_name, page) => {
    for (const stacked of [false, true]) {
      const shown = words(draw(content, page, { stacked }))
      for (const text of [content.title, content.organization, content.period.label, page.message?.text, page.body?.text, ...saidBy(page)]) {
        if (text) expect(shown).toContain(text.replace(/\s+/g, " "))
      }
      expect(shown).toContain(`Page ${content.pages.indexOf(page) + 1} of ${content.pages.length}`)
    }
  })
})

const named = Object.fromEntries(documents)
const component = <C extends ReportContentPage["component"]>(content: ReportContent, name: C) => content.pages.find((page) => page.component === name) as Extract<ReportContentPage, { component: C }>

describe("a page", () => {
  it("says on every page that it is a draft, and an issued one when it was issued, by the report's day", () => {
    const content = named["shares-month"]
    expect(words(draw(content, content.pages[0], { draft: true }))).toMatch(/Draft .*Draft, not issued/)
    // 19:00 UTC is the next day in Colombo.
    const issued = words(draw(content, content.pages[0], { issuedOn: "2026-12-01T19:00:00Z" }))
    expect(issued).toContain("Issued on 2 December 2026")
    expect(issued).not.toContain("Draft")
  })

  it("shows the logo in place of the name, and the name where there is none", () => {
    const content = named["shares-month"]
    expect(draw(content, content.pages[0], { logo: "/logo" })).toContain(`src="/logo" alt="${content.organization}"`)
    expect(draw({ ...content, logo: false }, content.pages[0], { logo: "/logo" })).not.toContain("<img")
  })

  it("says better and worse in words, not by colour alone", () => {
    const verdicts = documents.flatMap(([, content]) =>
      content.pages.flatMap((page) => (page.component === "figures" ? page.figures.filter((figure) => figure.verdict).map((figure) => [content, page, figure.verdict] as const) : [])),
    )
    expect(verdicts.length).toBeGreaterThan(0)
    for (const [content, page, verdict] of verdicts) expect(words(draw(content, page))).toContain(verdict === "better" ? "✓ Better" : "! Worse")
  })

  it("has a percentage beside the name of each part of a doughnut, and all of them add up to 100", () => {
    const content = named["shares-month"]
    const page = component(content, "comparison")
    const shares = page.comparison.shares!
    const sum = shares.parts.reduce((total, part) => total + part.percent, shares.others?.percent ?? 0)
    expect(Math.round(sum * 10) / 10).toBe(100)
    const shown = words(draw(content, page))
    for (const part of shares.parts) expect(shown).toContain(`${page.comparison.rows[part.row].name} ${part.text}`)
  })

  it("keeps its groups closed until they are opened, by a button that says of what", () => {
    const content = documents.map(([, one]) => one).find((one) => one.pages.some((page) => page.component === "comparison" && !page.comparison.shares && page.comparison.rows.some((row) => row.devices.length)))!
    const page = content.pages.find((one) => one.component === "comparison" && one.comparison.rows.some((row) => row.devices.length))!
    expect(draw(content, page)).toMatch(/aria-expanded="false" aria-label="Devices of /)
  })

  it("opens a figure only where something can show it", () => {
    const content = documents.map(([, one]) => one).find((one) => one.pages.some((page) => page.component === "figures"))!
    const page = component(content, "figures")
    expect(draw(content, page)).not.toContain("<button")
    expect(draw(content, page, { onOpen: () => undefined })).toContain("<button")
  })
})
