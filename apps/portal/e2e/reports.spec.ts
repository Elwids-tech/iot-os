import AxeBuilder from "@axe-core/playwright"
import { expect, test, type Page } from "@playwright/test"
import { expectPhoneFit } from "./support/phone-fit"
import { MANAGEMENT, definition, draftId, issuedId, mockReports, reportId, reports } from "./support/reports-mock"

/** Making, editing, issuing and reading a management report (spec 046, story 1) on mocked API answers. */
const settled = (page: Page) =>
  page.evaluate(() => Promise.all(document.getAnimations().filter((one) => one.effect?.getComputedTiming().iterations !== Infinity).map((one) => one.finished.catch(() => null))).then(() => undefined))
const violations = async (page: Page) => {
  await settled(page)
  return (await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa"]).analyze()).violations.map((one) => ({ id: one.id, nodes: one.nodes.map((node) => node.target) }))
}
const pagesOf = (page: Page) => page.getByRole("navigation", { name: "Pages", exact: true }).getByRole("button")

test("makes a report from a purpose, devices and a reading for each make", async ({ page }) => {
  const mock = await mockReports(page, { empty: true })
  await page.goto(reports)
  await expect(page.getByText("No reports yet")).toBeVisible()
  await page.getByRole("button", { name: "New report" }).first().click()
  const dialog = page.getByRole("dialog", { name: "New report" })
  await expect(dialog.getByRole("radio", { name: /Management review/ })).toBeChecked()
  expect(await violations(page)).toEqual([])
  await dialog.getByRole("button", { name: "Next" }).click()
  await expect(dialog.getByText(/A main meter and the meters behind it count twice/)).toBeVisible()
  await expect(dialog.getByRole("button", { name: "Make report" })).toBeDisabled()
  await dialog.getByRole("checkbox", { name: "Select Dryer 1" }).click()
  await dialog.getByRole("checkbox", { name: "Select Dryer 2" }).click()
  await dialog.getByRole("button", { name: "Make report" }).click()
  // Two readings fit the same make: the person says which.
  await dialog.getByRole("combobox", { name: "Energy of Energy meter" }).click()
  await page.getByRole("option", { name: "Energy since the reset" }).click()
  await dialog.getByRole("button", { name: "Make report" }).click()
  await expect(page).toHaveURL(new RegExp(`${reportId}`))
  await expect(page.getByLabel("Title of the report")).toHaveValue("Operations review")
  expect(mock.suggestions).toEqual([expect.objectContaining({ starter: "management", device_uuids: expect.any(Array) })])
  const made = mock.created[0] as { definition: ReturnType<typeof definition> }
  const chosen = made.definition.measures[0].readings.map((one) => one.parameter_uuid.slice(-1))
  expect(chosen).toEqual(["3", "3", "1"])
  expect(mock.errors).toEqual([])
})

test("saves words, settings and the order of pages by itself", async ({ page }) => {
  const mock = await mockReports(page)
  await page.goto(`${reports}/${reportId}`)
  await expect(pagesOf(page)).toHaveCount(6)
  const settings = page.getByRole("tabpanel", { name: "Page" })
  await page.getByRole("region", { name: "Words" }).getByLabel("Message").fill("Energy fell because dryer 2 stood still")
  await expect(page.getByRole("heading", { name: "Energy fell because dryer 2 stood still" })).toBeVisible()
  await expect(page.getByRole("status").filter({ hasText: "Saved" })).toBeVisible()
  expect(mock.saves.at(-1)?.texts?.p1.message).toMatchObject({ text: "Energy fell because dryer 2 stood still" })
  expect(await violations(page)).toEqual([])

  // Bars to a doughnut with its percentages, by keyboard.
  await pagesOf(page).nth(1).focus()
  await page.keyboard.press("Enter")
  await settings.getByRole("radio", { name: "Bars" }).focus()
  await page.keyboard.press("ArrowRight")
  await expect(settings.getByRole("radio", { name: "Doughnut" })).toBeFocused()
  await page.keyboard.press("Space")
  await expect(settings.getByRole("radio", { name: "Doughnut" })).toBeChecked()
  await expect(page.getByRole("cell", { name: "17.5%" })).toBeVisible()
  // The small parts are drawn as one, and keep their own rows.
  await expect(page.getByRole("cell", { name: "2.9%" })).toBeVisible()
  expect(mock.saves.at(-1)?.definition.pages[1]).toMatchObject({ draw: "doughnut", combined: true })
  expect(await violations(page)).toEqual([])

  await page.getByRole("button", { name: "Move this page down" }).click()
  await expect(pagesOf(page).nth(2)).toHaveAttribute("aria-current", "page")
  await expect.poll(() => mock.saves.at(-1)?.definition.pages.map((one) => one.id)).toEqual(["p1", "p3", "p2", "p4", "p5", "about"])

  await page.getByRole("button", { name: "Remove this page" }).click()
  await expect(pagesOf(page)).toHaveCount(5)
  await page.getByRole("button", { name: "Undo" }).click()
  await expect(pagesOf(page)).toHaveCount(6)

  await page.getByRole("button", { name: "Add a component" }).first().click()
  await page.getByRole("menuitem", { name: /^Text/ }).click()
  await expect(pagesOf(page)).toHaveCount(7)
  // The page about the data stays the last one and cannot be moved.
  await pagesOf(page).last().click()
  await expect(page.getByRole("button", { name: "Move this page up" })).toBeDisabled()
  await expect(page.getByRole("button", { name: "Remove this page" })).toBeDisabled()
  await expect.poll(() => mock.saves.at(-1)?.definition.pages.at(-1)?.component).toBe("about")
  expect(mock.errors).toEqual([])
})

test("groups devices, sets a price and a target, and takes a page away only when asked", async ({ page }) => {
  const mock = await mockReports(page)
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "Devices and targets" }).click()
  const panel = page.getByRole("dialog", { name: "Devices and targets" })
  await expect(panel.getByText(/A main meter and the meters behind it count twice/)).toBeVisible()
  await panel.getByLabel("Price of one kWh").fill("0,20")
  await panel.getByLabel("Currency").fill("eur")
  await panel.getByRole("button", { name: "Add a target" }).click()
  const target = panel.getByRole("group", { name: "Target 1" })
  await target.getByRole("combobox", { name: "Of" }).click()
  await page.getByRole("option", { name: "Compressed air" }).click()
  await target.getByLabel("Target for a month").fill("16000")
  await expect.poll(() => mock.saves.at(-1)?.definition.targets).toEqual([{ measure: "energy", figure: "total", group: "g2", value: 16000, better: "lower", for: "month" }])
  expect(mock.saves.at(-1)?.definition.measures[0].price).toEqual({ amount: 0.2, currency: "EUR" })
  expect(await violations(page)).toEqual([])
  await panel.getByRole("button", { name: "Remove Compressor 1 from Energy" }).click()
  // Its group and the group's target go with the device; the other pages keep theirs.
  await expect.poll(() => mock.saves.at(-1)?.definition.groups.map((one) => one.name)).toEqual(["Dryers"])
  expect(mock.saves.at(-1)?.definition.targets).toEqual([])
  await panel.getByRole("button", { name: "Remove Energy" }).click()
  const confirm = page.getByRole("alertdialog")
  await expect(confirm).toContainText("pages go with it")
  await confirm.getByRole("button", { name: "Cancel" }).click()
  await expect(panel.getByRole("group", { name: "Energy" })).toBeVisible()
  expect(mock.errors).toEqual([])
})

test("says what was refused and where, and keeps the other version of a report changed twice", async ({ page }) => {
  const mock = await mockReports(page)
  await page.goto(`${reports}/${reportId}`)
  await expect(pagesOf(page)).toHaveCount(6)
  mock.kept.refuse.push({ status: 422, body: { message: "Check the fields.", errors: { "texts.p1.message": ["The message is too long."] } } })
  const message = page.getByRole("region", { name: "Words" }).getByLabel("Message")
  await message.fill("Too long")
  await expect(page.getByText("The message is too long.")).toBeVisible()
  await expect(pagesOf(page).first()).toContainText("Needs a change")
  await expect(page.getByRole("status").filter({ hasText: "Not saved" })).toBeVisible()
  await message.fill("Short")
  await expect(page.getByRole("status").filter({ hasText: /^Saved$/ })).toBeVisible()

  Object.assign(mock.kept, { revision: 9, definition: { ...mock.kept.definition, title: "Renamed by someone else" } })
  await message.fill("Mine")
  await expect(page.getByRole("alert")).toContainText("Someone else changed this report")
  await page.getByRole("button", { name: "Load the report as it is now" }).click()
  await expect(page.getByLabel("Title of the report")).toHaveValue("Renamed by someone else")
  await expect(page.getByText("Someone else changed this report")).toHaveCount(0)
  expect(mock.errors).toEqual([])
})

test("issues what was looked at, after what is in the way and what to know", async ({ page }) => {
  const mock = await mockReports(page)
  mock.kept.blocks = [{ code: "open_question", page_id: "p5", message: "Page 5 still has a question." }]
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "Issue…" }).click()
  const dialog = page.getByRole("dialog", { name: "Issue November 2026" })
  await expect(dialog.getByText("Page 5 still has a question.")).toBeVisible()
  await expect(dialog.getByRole("button", { name: "Issue", exact: true })).toBeDisabled()
  await dialog.getByRole("button", { name: "Go to page" }).click()
  await expect(pagesOf(page).nth(4)).toHaveAttribute("aria-current", "page")

  Object.assign(mock.kept, { blocks: [], warnings: [{ code: "empty_page", page_id: "p5", message: "Page 5 is empty." }] })
  await page.getByRole("button", { name: "Issue…" }).click()
  await expect(dialog.getByText("Page 5 is empty.")).toBeVisible()
  await expect(dialog.getByRole("button", { name: "Issue", exact: true })).toBeDisabled()
  expect(await violations(page)).toEqual([])
  await dialog.getByRole("checkbox", { name: "I have read this" }).click()
  await dialog.getByRole("button", { name: "Issue", exact: true }).click()
  await expect(page.getByText(/Issued on 2 December 2026/).first()).toBeVisible()
  expect(mock.issues).toEqual([{ revision: 1, calculation_uuid: expect.any(String), accept: ["empty_page"] }])
  expect(mock.errors).toEqual([])
})

test("shows what an agent prepared, and what of it waits for the person", async ({ page }) => {
  const mock = await mockReports(page)
  const by = "agent" as const
  mock.kept.definition.measures[1].limit = { value: -18, set_by: "agent" }
  mock.kept.definition.measures[0].price = { amount: 0.2, currency: "EUR", set_by: "agent" }
  mock.kept.definition.targets = [{ measure: "energy", figure: "total", group: null, value: 16000, better: "lower", for: "month", set_by: "agent" }]
  mock.kept.texts = {
    p1: {
      message: { text: "Energy fell by 35 kWh", by, based_on: null, unmatched: [{ text: "35 kWh", confirmed_by: null }] },
      body: { text: "Dryer 2 stood still. [[Why did it stand still?]]", by, based_on: null, unmatched: [] },
    },
    p5: { message: null, body: null, actions: [{ id: "a1", what: "Look at dryer 2", who: null, by_date: null, state: "open", note: null, set_by: "agent" }], decision: "Buy a dryer", decision_by: "agent" },
  }
  mock.kept.blocks = [
    { code: "open_question", page_id: "p1", message: "Page 1 has an open question: Why did it stand still?" },
    { code: "unconfirmed_number", page_id: "p1", message: "Page 1 says 35 kWh." },
  ]
  mock.kept.warnings = [{ code: "actions_not_confirmed", page_id: "p5", message: "Page 5 has an action of an AI." }]
  await page.goto(`${reports}/${reportId}`)
  await expect(pagesOf(page).first()).toContainText("Has a question")
  await expect(pagesOf(page).nth(4)).toContainText("To confirm")
  const settings = page.getByRole("tabpanel", { name: "Page" })
  const words = page.getByRole("region", { name: "Words" })
  await expect(words.getByText("Drafted by an AI agent.")).toHaveCount(2)
  await expect(words.getByRole("group", { name: /^Answer this in the text/ })).toContainText("Why did it stand still?")
  expect(await violations(page)).toEqual([])

  // A number no figure has: the person stands for it, and what they typed before is saved first.
  await words.getByLabel("Explanation").fill("Dryer 2 stood still for a repair.")
  await expect(words.getByRole("group", { name: /^Answer/ })).toHaveCount(0)
  await words.getByRole("button", { name: "Confirm 35 kWh" }).click()
  await expect(words.getByRole("button", { name: "Confirm 35 kWh" })).toHaveCount(0)
  expect(mock.confirmed).toEqual([{ page_id: "p1", text: "35 kWh" }])
  expect(mock.saves.at(-1)?.texts?.p1.body).toMatchObject({ text: "Dryer 2 stood still for a repair." })
  await expect(words.getByText("Drafted by an AI agent.")).toHaveCount(1)

  // Its action and its decision, confirmed or changed.
  await pagesOf(page).nth(4).click()
  await settings.getByRole("button", { name: "Confirm action 1" }).click()
  await settings.getByLabel("Decision needed").fill("Buy a second dryer")
  await expect.poll(() => mock.saves.at(-1)?.texts?.p5.decision).toBe("Buy a second dryer")
  expect(mock.saves.at(-1)?.texts?.p5.decision_by).toBeUndefined()
  expect(mock.saves.at(-1)?.texts?.p5.actions?.[0]).toMatchObject({ what: "Look at dryer 2" })
  expect(mock.saves.at(-1)?.texts?.p5.actions?.[0].set_by).toBeUndefined()

  // Its limit, price and target.
  await page.getByRole("button", { name: /Devices and targets\s*3 to confirm/ }).click()
  const panel = page.getByRole("dialog", { name: "Devices and targets" })
  await expect(panel.getByText("An AI set this limit.")).toBeVisible()
  expect(await violations(page)).toEqual([])
  for (const what of ["the limit", "the price", "target 1"]) await panel.getByRole("button", { name: `Confirm ${what}` }).click()
  await expect.poll(() => mock.saves.at(-1)?.definition.targets).toEqual([{ measure: "energy", figure: "total", group: null, value: 16000, better: "lower", for: "month" }])
  expect(mock.saves.at(-1)?.definition.measures[1].limit).toEqual({ value: -18, set_by: "person" })
  expect(mock.saves.at(-1)?.definition.measures[0].price).toEqual({ amount: 0.2, currency: "EUR" })
  await panel.getByRole("button", { name: "Close" }).click()
  await expect(page.getByRole("button", { name: "Devices and targets", exact: true })).toBeVisible()
  expect(mock.errors).toEqual([])
})

test("goes back to an earlier version, and goes on editing from there", async ({ page }) => {
  const mock = await mockReports(page)
  const asha = { user_id: 1, name: "Asha Perera" }
  const edition = { uuid: draftId, starts_on: "2026-11-01", ends_on: "2026-11-30" }
  Object.assign(mock.kept, { revision: 3, definition: { ...definition(), title: "By the agent" } })
  mock.kept.back[1] = { definition: definition(), texts: { p1: { message: { text: "My own words", by: "person", based_on: null, unmatched: [] }, body: null } } }
  mock.kept.versions = [
    { revision: 3, origin: "agent", title: "By the agent", pages: 6, edition, by: asha, at: "2026-12-02T10:05:00Z", current: true },
    { revision: 1, origin: null, title: "Operations review", pages: 6, edition, by: asha, at: "2026-12-02T09:00:00Z", current: false },
  ]
  await page.goto(`${reports}/${reportId}`)
  await expect(page.getByLabel("Title of the report")).toHaveValue("By the agent")
  await page.getByRole("button", { name: "More for this report" }).click()
  await page.getByRole("menuitem", { name: "Versions…" }).click()
  const dialog = page.getByRole("dialog", { name: "Versions" })
  await expect(dialog.getByRole("listitem")).toHaveCount(2)
  await expect(dialog.getByRole("listitem").first()).toContainText("AI agent")
  await expect(dialog.getByRole("listitem").first()).toContainText("Now")
  expect(await violations(page)).toEqual([])
  await dialog.getByRole("button", { name: /^Go back to/ }).click()
  await expect(dialog).toHaveCount(0)
  await expect(page.getByLabel("Title of the report")).toHaveValue("Operations review")
  const message = page.getByRole("region", { name: "Words" }).getByLabel("Message")
  await expect(message).toHaveValue("My own words")
  // The next save names the revision that going back gave.
  await message.fill("And more")
  await expect.poll(() => mock.saves.at(-1)).toMatchObject({ revision: 4, definition: { title: "Operations review" } })
  await expect(page.getByRole("status").filter({ hasText: /^Saved$/ })).toBeVisible()
  expect(mock.errors).toEqual([])
})

test("opens the PDF from an agent's link, of a draft and of an issued edition", async ({ page, browser }) => {
  const mock = await mockReports(page)
  await page.goto(`${reports}/${reportId}/${draftId}?pdf=1`)
  const dialog = page.getByRole("dialog", { name: /Operations review, November 2026, draft/ })
  await expect(dialog).toBeVisible()
  await expect.poll(() => mock.pdfs.length).toBeGreaterThan(0)
  await dialog.getByRole("button", { name: "Close" }).click()
  await expect(page).toHaveURL(new RegExp(`${draftId}$`))
  await expect(page.getByLabel("Title of the report")).toBeVisible()
  const other = await (await browser.newContext()).newPage()
  await mockReports(other, { state: "issued", edit: false })
  await other.goto(`${reports}/${reportId}/${issuedId}?pdf=1`)
  await expect(other.getByRole("dialog", { name: /November 2026/ })).toBeVisible()
  await other.context().close()
  expect(mock.errors).toEqual([])
})

test("reads an issued report, opens a figure and downloads its PDF", async ({ page }) => {
  const mock = await mockReports(page, { state: "issued" })
  await page.goto(`${reports}/${reportId}/${issuedId}`)
  await expect(page.getByRole("list", { name: "Pages" }).getByRole("listitem").filter({ has: page.getByText(/^Page \d of 6$/) })).toHaveCount(6)
  expect(await violations(page)).toEqual([])
  await page.getByRole("button", { name: /^Energy/ }).first().click()
  // The devices the figure is made of, and none of those that measure something else.
  await expect(page.getByRole("dialog").getByText("24 devices").first()).toBeVisible()
  await expect(page.getByRole("dialog").getByRole("listitem").filter({ hasText: "Line 1" })).toBeVisible()
  await expect(page.getByRole("dialog").getByRole("listitem")).toHaveCount(24)
  await page.keyboard.press("Escape")
  const [file] = await Promise.all([page.waitForEvent("download"), page.getByRole("button", { name: "Download PDF" }).click()])
  expect(file.suggestedFilename()).toBe("Operations review, November 2026.pdf")
  await page.getByRole("button", { name: "More for this edition" }).click()
  const [slides] = await Promise.all([page.waitForEvent("download"), page.getByRole("menuitem", { name: "Download for PowerPoint" }).click()])
  expect(slides.suggestedFilename()).toBe("Operations review, November 2026.pptx")
  expect(mock.errors).toEqual([])
})

test("shows a time against its target", async ({ page }) => {
  const mock = await mockReports(page, { state: "issued", edit: false })
  const times = MANAGEMENT.pages.find((one) => one.component === "times")!
  if (times.component !== "times") throw new Error("the example has no times")
  const [first, ...rest] = times.times.rows
  const over = { value: 3600, text: "1 h", difference_text: "1 h over target", met: false }
  mock.kept.pages = [{ ...times, times: { ...times.times, rows: [{ ...first!, target: over }, ...rest] } }]
  await page.goto(`${reports}/${reportId}/${issuedId}`)
  await expect(page.getByRole("columnheader", { name: "Against its target" })).toBeVisible()
  await expect(page.getByRole("row", { name: /^Store 1/ })).toContainText("1 h over target")
  await expect(page.getByRole("row", { name: /^Store 2/ })).not.toContainText("target")
  expect(await violations(page)).toEqual([])
  expect(mock.errors).toEqual([])
})

test("offers the alerts a device had in the period, and says when it had more", async ({ page }) => {
  const mock = await mockReports(page)
  const asked: URLSearchParams[] = []
  await page.route("**/alerts?*", (route) => {
    asked.push(new URL(route.request().url()).searchParams)
    return route.fulfill({ json: { data: [], meta: { current_page: 1, last_page: 2, per_page: 100, total: 140 } } })
  })
  await page.goto(`${reports}/${reportId}`)
  await pagesOf(page).nth(3).click()
  const settings = page.getByRole("tabpanel", { name: "Page" })
  await settings.getByRole("combobox", { name: /^Choose them yourself/ }).click()
  await page.getByRole("option").first().click()
  await expect(settings.getByText(/It had 140 more\./)).toBeVisible()
  expect(Object.fromEntries(asked.at(-1)!)).toMatchObject({ raised_from: "2026-11-01T00:00:00.000Z", raised_to: "2026-12-01T00:00:00.000Z" })
  expect(mock.errors).toEqual([])
})

test("lists reports, deletes one after asking, and keeps them from who may not see them", async ({ page, browser }) => {
  const mock = await mockReports(page)
  await page.goto(reports)
  await expect(page.getByRole("link", { name: "Reports", exact: true })).toBeVisible()
  const row = page.getByRole("row", { name: /Operations review/ })
  await expect(row).toContainText("November 2026")
  await expect(row).toContainText("Nobody")
  await row.getByRole("button").last().click()
  await page.getByRole("menuitem", { name: /Delete/ }).click()
  await page.getByRole("alertdialog").getByRole("button", { name: /Delete/ }).click()
  await expect(page.getByText("No reports yet")).toBeVisible()
  expect(mock.errors).toEqual([])
  const other = await browser.newPage()
  await mockReports(other, { may: { view: false, create: false, manage: false } })
  await other.goto(new URL(reports, page.url()).href)
  await expect(other.getByText("You cannot see reports here")).toBeVisible()
  await expect(other.getByRole("link", { name: "Reports", exact: true })).toHaveCount(0)
  await other.close()
})

test.describe("on a phone", () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true })
  test("edits and reads", async ({ page }) => {
    const mock = await mockReports(page)
    await page.goto(`${reports}/${reportId}/${draftId}`)
    await expect(page.getByText("Draft, not issued").first()).toBeVisible()
    await expectPhoneFit(page)
    await page.getByRole("button", { name: "Devices and targets" }).click()
    await expect(page.getByRole("dialog", { name: "Devices and targets" })).toBeVisible()
    await expectPhoneFit(page)
    mock.kept.issued = true
    await page.goto(`${reports}/${reportId}`)
    await expect(page.getByText("Page 6 of 6")).toBeVisible()
    await expectPhoneFit(page)
    expect(mock.errors).toEqual([])
  })
})
