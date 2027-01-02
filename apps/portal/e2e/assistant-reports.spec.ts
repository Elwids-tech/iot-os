import AxeBuilder from "@axe-core/playwright"
import { expect, test, type Page } from "@playwright/test"
import type { AssistantReportChange, ReportTexts } from "@iot-os/api-client"
import { mockAssistant, mockRun, openAssistant, openConversation, type MockConversation } from "./assistant-mock"
import { expectPhoneFit } from "./support/phone-fit"
import { MANAGEMENT, definition, draftId, mockReports, org, reportId, reports } from "./support/reports-mock"

/** Reports drafted in the conversation, which the person looks at and saves (spec 046, story 2). */
const settled = (page: Page) =>
  page.evaluate(() => Promise.all(document.getAnimations().filter((one) => one.effect?.getComputedTiming().iterations !== Infinity).map((one) => one.finished.catch(() => null))).then(() => undefined))
const violations = async (page: Page, part: string) => {
  await settled(page)
  return (await new AxeBuilder({ page }).include(part).withTags(["wcag2a", "wcag2aa"]).analyze()).violations.map((one) => ({ id: one.id, nodes: one.nodes.map((node) => node.target) }))
}

const calculation = "28b842d4-dbe9-44b7-a82f-8409bf316c01"
const said = (message: string): ReportTexts[string] => ({ message: { text: message, by: "assistant", based_on: null, unmatched: [] }, body: null })
const texts: ReportTexts = { p1: said("Energy use fell by 4.2%"), p2: said("Compressed air used the most") }
const reasons = { p1: "Management decides from these figures.", p2: "Shows where the energy goes." }

type Change = Partial<Omit<AssistantReportChange, "document">> & { document?: Partial<NonNullable<AssistantReportChange["document"]>> }
/** A proposal as the server keeps it, with the report as it would be while it waits. */
const drafted = (id: string, status: string, { document, ...change }: Change = {}, result: object | null = null) => ({
  id, section: "report_change", status, subject_id: "s-1", summary: "Operations review", draft_revision: 1, content_hash: `hash-${id}`, before: {}, evidence: [], diagnostics: [], result,
  changes: {
    report: { uuid: null, title: "Operations review" }, starts_on: "2026-11-01", ends_on: "2026-11-30",
    changes: [{ change: "added", what: "report", name: "Operations review" }], left_out: [], sentences_left_out: [],
    document: { definition: definition(), texts, reasons, calculation_uuid: calculation, ...document }, ...change,
  },
  created_at: new Date(Date.now() - 200000).toISOString(),
})
const saved = (revision: number, created: boolean) => ({ report_uuid: reportId, edition_uuid: draftId, name: "Operations review", revision, created })

async function setup(page: Page, { proposals = [] as object[], decide = undefined as undefined | ((path: string, body: any) => unknown), enabled = true, readings = true, exists = true } = {}) {
  const mock = await mockReports(page, { empty: !exists })
  await page.route("**/overview", (route) =>
    route.fulfill({
      json: {
        data: {
          generated_at: new Date().toISOString(), devices: { total: 4, online: 4, offline: 0, stale: 0, unknown: 0 },
          alerts: { active: 0, unacknowledged: 0, latest_active: [] }, automations: { active: 0, failed: 0, suspended: 0 }, discovery: { pending: 0 },
        },
      },
    }),
  )
  const previews = { asked: [] as any[], read: 0, status: "ready", done: 8, gone: false, first: texts as ReportTexts }
  await page.route(`**/api/v1/organizations/${org}/report-previews**`, async (route) => {
    const input = route.request().method() === "POST" ? route.request().postDataJSON() : null
    if (input) previews.asked.push(input)
    else {
      previews.read++
      if (previews.gone) return route.fulfill({ status: 404, json: { message: "Not found." } })
    }
    const shown = { ...MANAGEMENT, title: "Operations review", pages: MANAGEMENT.pages.map((one, i) => ({ ...one, id: one.component === "about" ? "about" : `p${i + 1}`, message: previews.first[`p${i + 1}`]?.message ? { text: previews.first[`p${i + 1}`].message!.text, by: "assistant" as const } : one.component === "about" ? one.message : null })) }
    return route.fulfill({
      json: {
        data: {
          calculation: { uuid: input ? "28b842d4-dbe9-44b7-a82f-8409bf316c02" : calculation, status: input ? "ready" : previews.status, done: previews.done, of: 8, finished_at: null },
          content: shown,
          blocks: [{ code: "open_question", page_id: "p2", message: "Page 2 has a question: Why did compressed air use more?" }],
          warnings: [],
        },
      },
    })
  })
  const conversation: MockConversation = { id: "c-1", title: "The report", runs: [mockRun("r-1", "Make last month's report", "I drafted it for plant management.")], detail: () => ({ proposals }) }
  const { requests } = await mockAssistant(page, { conversations: [conversation], enabled, readings: { enabled: readings, may_change: false }, ...(decide && { decide }) })
  return { mock, previews, conversation, requests }
}
const whole = (page: Page) => page.goto(`/organizations/${org}/assistant/c-1`)
const group = (page: Page, name: string) => page.getByRole("group", { name, exact: true })
const beside = (page: Page) => page.getByRole("complementary", { name: "Report", exact: true })
const pages = (page: Page) => beside(page).getByRole("list", { name: "Pages" }).getByRole("article")

test("a new report is seen with its figures and reasons, changed in words, and saved", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const first = drafted("one", "pending", { left_out: ["The same month last year"], sentences_left_out: [{ page_id: "p1", field: "body", sentence: "It saved 9,000 euros." }] })
  const proposals: any[] = [first]
  const decisions: any[] = []
  const { mock, conversation, previews } = await setup(page, {
    proposals,
    exists: false,
    decide: (path, body) => {
      decisions.push({ path, ...body })
      Object.assign(proposals[1], { status: "applied", result: saved(1, true) })
      Object.assign(mock.kept, { exists: true })
      return { result: proposals[1].result, run: null, notice: null }
    },
  })
  await whole(page)
  const card = group(page, "Draft of Operations review")
  await expect(card.getByRole("list", { name: "Pages" }).getByRole("listitem")).toHaveText(["Energy use fell by 4.2%", "Compressed air used the most", "Trend", "Alerts", "Actions and decision"])
  await expect(card.getByRole("list", { name: "Not in the report" })).toHaveText("The same month last year")
  await expect(card.getByRole("list", { name: "Left out, because nobody gave the number" })).toHaveText("It saved 9,000 euros.")
  // What stands beside has the buttons.
  await expect(card.getByRole("button", { name: "Save report" })).toBeHidden()

  const side = beside(page)
  await expect(side.getByText("November 2026. Draft, not saved yet.")).toBeVisible()
  await expect(pages(page).first().getByRole("heading", { name: "Energy use fell by 4.2%" })).toBeVisible()
  // A name keeps its words whole beside the bars and five columns.
  const name = pages(page).nth(1).getByRole("rowheader", { name: /Compressed air/ })
  expect((await name.boundingBox())!.height).toBeLessThan(45)
  await expect(side.getByText("Management decides from these figures.")).toBeVisible()
  await expect(side.getByRole("list", { name: "Before it can be issued" })).toHaveText("Page 2 has a question: Why did compressed air use more?")
  expect(await violations(page, "main")).toEqual([])
  expect(mock.saves).toEqual([])

  // A change in words: the next draft takes its place, and the first says nothing more.
  Object.assign(first, { status: "superseded" })
  proposals.push(drafted("two", "pending", { document: { calculation_uuid: "28b842d4-dbe9-44b7-a82f-8409bf316c03" } }))
  previews.first = { ...texts, p1: said("Two dryers used less") }
  conversation.runs!.push(mockRun("r-2", "Name the dryers", "I named them."))
  await expect(pages(page).first().getByRole("heading", { name: "Two dryers used less" })).toBeVisible()
  await expect(page.getByText(/was not saved/)).toHaveCount(0)

  await side.getByRole("button", { name: "Full-size preview" }).click()
  const preview = page.getByRole("dialog", { name: "Operations review" })
  await expect(preview.getByRole("heading", { name: "Two dryers used less" })).toBeVisible()
  expect(await violations(page, '[role="dialog"]')).toEqual([])
  await preview.getByRole("button", { name: "Back to the conversation" }).click()

  await side.getByRole("button", { name: "Save report" }).click()
  await expect(group(page, "Saved Operations review").getByText("A draft until you issue it. Only you and people who manage reports can open it.")).toBeVisible()
  await expect(side.getByText(/Saved, not issued\./)).toBeVisible()
  expect(decisions).toEqual([{ path: expect.stringContaining("two"), decision: "approve", content_hash: "hash-two", request_id: expect.any(String) }])
  expect(mock.errors).toEqual([])
})

test("a draft kept without a list of what was cut opens", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  // The first version kept null when no sentence was cut, and those drafts are still there.
  const { mock } = await setup(page, { proposals: [drafted("one", "pending", { sentences_left_out: null })], exists: false })
  await whole(page)
  await expect(group(page, "Draft of Operations review").getByRole("list", { name: "Pages" })).toBeVisible()
  await expect(pages(page).first().getByRole("heading", { name: "Energy use fell by 4.2%" })).toBeVisible()
  await expect(page.getByText("This page hit a problem")).toHaveCount(0)
  expect(mock.errors).toEqual([])
})

test("issuing is the person's, in the report's own dialog", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const { mock } = await setup(page, { proposals: [drafted("one", "applied", { document: undefined }, saved(1, true))] })
  await whole(page)
  const side = beside(page)
  await expect(side.getByText(/^November 2026\. Saved, not issued\./)).toBeVisible()
  await side.getByRole("button", { name: "Issue…" }).click()
  const dialog = page.getByRole("dialog", { name: "Issue November 2026" })
  await expect(dialog.getByText("Nothing is in the way.")).toBeVisible()
  await dialog.getByRole("button", { name: "Issue", exact: true }).click()
  await expect(dialog).toHaveCount(0)
  await expect(group(page, "Saved Operations review").getByText("November 2026 is issued.")).toBeVisible()
  expect(mock.issues).toHaveLength(1)
  await expect(page.getByRole("button", { name: "Issue…" })).toHaveCount(0)
  // Sharing and sending are the person's as well, in their own dialogs.
  const card = group(page, "Saved Operations review")
  await card.getByRole("button", { name: "Share…" }).click()
  await expect(page.getByRole("dialog", { name: /Share/ })).toBeVisible()
  await page.keyboard.press("Escape")
  await card.getByRole("button", { name: "Send…" }).click()
  await expect(page.getByRole("dialog", { name: /Send/ })).toBeVisible()
  await page.keyboard.press("Escape")
  expect(mock.errors).toEqual([])
})

test("a change says what differs, is refused when the report moved on, and can be discarded", async ({ page }) => {
  const waiting: any = drafted("one", "pending", {
    report: { uuid: reportId, title: "Operations review" },
    changes: [
      { change: "changed", what: "page", id: "p2", name: "comparison", fields: ["draw"] },
      { change: "changed", what: "words", id: "p2", name: "comparison", fields: ["message"] },
      { change: "added", what: "target", id: "energy total", name: "Energy" },
    ],
  })
  let moved = true
  const { mock } = await setup(page, {
    proposals: [waiting],
    decide: (_, body) => {
      if (moved && body.decision === "approve") return { refused: 409, message: "The report was saved again since this draft was made. Ask for the change again." }
      waiting.status = "dismissed"
      return { result: null, run: null, notice: null }
    },
  })
  await page.goto(`/organizations/${org}/devices`)
  await openConversation(page, "The report")
  const card = group(page, "Draft of Operations review")
  await expect(card.getByRole("list", { name: "What changes" }).getByRole("listitem")).toHaveText(["Change page 2, Comparison: kind of chart and message", "Add the target Energy"])
  await card.getByRole("button", { name: "Save changes" }).click()
  await expect(page.getByText("The report was saved again since this draft was made. Ask for the change again.")).toBeVisible()
  moved = false
  await card.getByRole("button", { name: "Discard" }).click()
  await expect(page.getByText("Discarded a draft of Operations review")).toBeVisible()
  expect(mock.saves).toEqual([])
  expect(mock.errors).toEqual([])
})

test("figures come in as they are read, and are read again after a day", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const { previews } = await setup(page, { proposals: [drafted("one", "pending")] })
  Object.assign(previews, { status: "running", done: 3 })
  await whole(page)
  await expect(beside(page).getByText("Reading the figures, 3 of 8")).toBeVisible()
  // What is in the way of issuing is known when the figures are.
  await expect(beside(page).getByRole("list", { name: "Before it can be issued" })).toHaveCount(0)
  Object.assign(previews, { status: "ready", done: 8 })
  await expect(beside(page).getByText(/Reading the figures/)).toHaveCount(0)
  await expect(beside(page).getByRole("list", { name: "Before it can be issued" })).toBeVisible()

  previews.gone = true
  await page.reload()
  await expect(pages(page).first()).toBeVisible()
  expect(previews.asked).toEqual([{ definition: expect.objectContaining({ title: "Operations review" }), texts: expect.anything(), starts_on: "2026-11-01", ends_on: "2026-11-30" }])
})

test("without reading data the layout is drafted, and the portal shows the figures", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const { previews } = await setup(page, { proposals: [drafted("one", "pending", { document: { texts: undefined } })], readings: false })
  previews.first = {}
  await whole(page)
  await expect(group(page, "Draft of Operations review").getByRole("list", { name: "Pages" }).getByRole("listitem").first()).toHaveText("Key figures")
  await expect(pages(page).first().getByRole("heading", { name: "No message yet" })).toBeVisible()
  const figure = MANAGEMENT.pages.find((one) => one.component === "figures")!
  if (figure.component === "figures") await expect(pages(page).first()).toContainText(figure.figures[0].text)
})

test("on the report's page the assistant knows the report, and the page follows what is saved", async ({ page }) => {
  await page.setViewportSize({ width: 1600, height: 900 })
  const waiting: any = drafted("one", "pending", { report: { uuid: reportId, title: "Operations review" }, changes: [{ change: "changed", what: "words", id: "p1", name: "figures", fields: ["message"] }] })
  const { mock, requests, conversation } = await setup(page, {
    proposals: [],
    decide: () => {
      mock.kept.revision++
      mock.kept.texts = { ...mock.kept.texts, p2: said("Compressed air used the most") }
      Object.assign(waiting, { status: "applied", result: saved(mock.kept.revision, false) })
      return { result: waiting.result, run: null, notice: null }
    },
  })
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("navigation", { name: "Pages", exact: true }).getByRole("button").nth(1).click()
  const panel = await openAssistant(page)
  await expect(panel.getByRole("button", { name: /Change this report/ })).toBeVisible()
  // Beside the panel the page is still large enough to read.
  expect((await page.getByRole("article").boundingBox())!.width).toBeGreaterThan(500)
  await panel.getByRole("combobox", { name: "Conversation" }).click()
  await page.getByRole("option", { name: "The report" }).click()
  await panel.getByLabel("Message the assistant").fill("Say what used the most")
  await page.keyboard.press("Enter")
  await expect.poll(() => requests.find((one) => one.path.endsWith("/messages"))?.body.page_context).toMatchObject({ item: { kind: "report", uuid: reportId }, can_show: ["reports"] })

  Object.assign(conversation, { runs: [mockRun("r-1", "Say what used the most", "I wrote it.")], detail: () => ({ proposals: [waiting] }) })
  await group(page, "Draft of Operations review").getByRole("button", { name: "Save changes" }).click()
  // The page that was open stays open, with the words that were saved.
  await expect(page.getByRole("tabpanel", { name: "Page" }).getByLabel("Message")).toHaveValue("Compressed air used the most")
  await expect(group(page, "Changed Operations review").getByRole("button", { name: "Undo this change" })).toBeVisible()
  await expect(page.getByText("Someone else changed this report")).toHaveCount(0)
  expect(mock.saves).toEqual([])
  expect(mock.errors).toEqual([])
})

test("@ names a report", async ({ page }) => {
  const { requests } = await setup(page)
  await page.goto(`/organizations/${org}/devices`)
  const panel = await openAssistant(page)
  await panel.getByLabel("Message the assistant").pressSequentially("Shorten @operations")
  await page.getByRole("option", { name: /Operations review/ }).click()
  await expect(panel.getByLabel("Message the assistant")).toHaveValue("Shorten @Operations review ")
  await page.keyboard.press("Enter")
  await expect.poll(() => requests.find((one) => one.path.endsWith("/messages"))?.body.page_context.mentions).toEqual([{ kind: "report", uuid: reportId }])
})

test("on a phone the draft opens over the conversation", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await setup(page, { proposals: [drafted("one", "pending")] })
  await whole(page)
  const card = group(page, "Draft of Operations review")
  await expect(beside(page)).toBeHidden()
  await card.getByRole("button", { name: "Look at the pages" }).click()
  const preview = page.getByRole("dialog", { name: "Operations review" })
  await expect(preview.getByRole("heading", { name: "Energy use fell by 4.2%" })).toBeVisible()
  await expect(preview.getByRole("button", { name: "Save report" })).toBeInViewport()
  await settled(page)
  await expectPhoneFit(page)
  expect(await violations(page, '[role="dialog"]')).toEqual([])
})

test("with the assistant switched off a report is still made, changed and issued by hand", async ({ page }) => {
  const { mock } = await setup(page, { enabled: false })
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("tabpanel", { name: "Page" }).getByLabel("Message").fill("Energy fell")
  await expect.poll(() => mock.saves.length).toBeGreaterThan(0)
  await page.getByRole("button", { name: "Issue…" }).click()
  await page.getByRole("dialog").getByRole("button", { name: "Issue", exact: true }).click()
  await expect.poll(() => mock.issues.length).toBe(1)
  await expect(page.getByText(/^Issued on/)).toBeVisible()
  expect(mock.errors).toEqual([])
})
