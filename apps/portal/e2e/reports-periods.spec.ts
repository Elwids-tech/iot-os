import AxeBuilder from "@axe-core/playwright"
import { expect, test, type Page } from "@playwright/test"
import { expectPhoneFit } from "./support/phone-fit"
import { issuedId, mockReports, nextId, reportId, reports } from "./support/reports-mock"

/** The next period of a report, and corrections (spec 046, story 4) on mocked API answers. */
const violations = async (page: Page) => {
  await page.evaluate(() => Promise.all(document.getAnimations().filter((one) => one.effect?.getComputedTiming().iterations !== Infinity).map((one) => one.finished.catch(() => null))).then(() => undefined))
  return (await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa"]).analyze()).violations.map((one) => ({ id: one.id, nodes: one.nodes.map((node) => node.target) }))
}
const text = (words: string) => ({ text: words, by: "person" as const, based_on: null, unmatched: [] })
const pagesOf = (page: Page) => page.getByRole("navigation", { name: "Pages", exact: true }).getByRole("button")

test("prepares the next period with the open actions, and the last words beside empty fields", async ({ page }) => {
  const mock = await mockReports(page, { state: "issued" })
  mock.kept.texts = {
    p1: { message: text("A warm November"), body: text("The curtain was torn.") },
    p5: {
      message: null, body: null, decision: "Approve a second curtain.",
      actions: [
        { id: "a1", what: "Fit the curtain", who: "Maintenance", by_date: "2026-12-15", state: "open", note: null },
        { id: "a2", what: "Order a seal", who: "Stores", by_date: null, state: "done", note: null },
      ],
    },
  }
  mock.kept.next = { starts_on: "2026-12-01", ends_on: "2026-12-31", over: true }
  await page.goto(`${reports}/${reportId}`)
  await expect(page.getByText(/^Issued on/)).toBeVisible()
  expect(await violations(page)).toEqual([])
  await page.getByRole("button", { name: "Prepare December 2026" }).click()
  await expect(page).toHaveURL(new RegExp(`${nextId}$`))
  await expect(page.getByText("Draft of December 2026")).toBeVisible()
  const settings = page.getByRole("tabpanel", { name: "Page" })
  const words = page.getByRole("region", { name: "Words" })
  await expect(words.getByLabel("Message")).toHaveValue("")
  await expect(words.getByText("For November 2026 it said")).toHaveCount(2)
  await expect(words.getByText("A warm November")).toBeVisible()
  await expect(words.getByText("The curtain was torn.")).toBeVisible()
  expect(await violations(page)).toEqual([])
  await pagesOf(page).nth(4).click()
  await expect(settings.getByLabel("What", { exact: true })).toHaveValue("Fit the curtain")
  await expect(settings.getByLabel("Who")).toHaveValue("Maintenance")
  await expect(settings.getByLabel("Decision needed")).toHaveValue("")
  await expect(settings.getByText("Approve a second curtain.")).toBeVisible()
  await expect(settings.getByRole("group", { name: "Action 2" })).toHaveCount(0)
  expect(mock.prepared).toEqual([{}])

  // November is as it was.
  await page.getByRole("combobox", { name: "Edition" }).click()
  await page.getByRole("option", { name: "November 2026", exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`${issuedId}$`))
  await expect(page.getByRole("heading", { name: "A warm November" })).toBeVisible()
  // With a draft there, nothing invites to prepare the one after it.
  await expect(page.getByRole("button", { name: /^Prepare/ })).toHaveCount(0)
  expect(mock.errors).toEqual([])
})

test("prepares another period, and says which are taken", async ({ page }) => {
  const mock = await mockReports(page, { state: "issued" })
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "More for this edition" }).click()
  await page.getByRole("menuitem", { name: "Prepare another period…" }).click()
  const dialog = page.getByRole("dialog", { name: "Prepare another period" })
  await dialog.getByRole("combobox", { name: "Period" }).click()
  await page.getByRole("option", { name: "November 2026", exact: true }).click()
  await expect(dialog.getByText("This report already has an edition for November 2026.")).toBeVisible()
  await expect(dialog.getByRole("button", { name: "Prepare", exact: true })).toBeDisabled()
  expect(await violations(page)).toEqual([])
  await dialog.getByRole("combobox", { name: "Period" }).click()
  await page.getByRole("option", { name: "October 2026", exact: true }).click()
  await dialog.getByRole("button", { name: "Prepare", exact: true }).click()
  await expect(page.getByText("Draft of October 2026")).toBeVisible()
  expect(mock.prepared).toEqual([{ starts_on: "2026-10-01", ends_on: "2026-10-31" }])
})

test("corrects an issued edition as a new version", async ({ page }) => {
  const mock = await mockReports(page, { state: "issued" })
  mock.kept.texts = { p1: { message: text("A warm November"), body: null } }
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "More for this edition" }).click()
  await page.getByRole("menuitem", { name: "Correct this edition…" }).click()
  const ask = page.getByRole("alertdialog", { name: "Correct November 2026?" })
  await expect(ask.getByText(/Version 1 stays as it is/)).toBeVisible()
  expect(await violations(page)).toEqual([])
  await ask.getByRole("button", { name: "Make version 2" }).click()
  await expect(page.getByText("Correction of November 2026, version 2")).toBeVisible()
  await expect(page.getByRole("region", { name: "Words" }).getByLabel("Message")).toHaveValue("A warm November")
  // It keeps its period.
  await page.getByRole("tab", { name: "Report" }).click()
  await expect(page.getByRole("combobox", { name: "Period of this draft" })).toBeDisabled()
  await expect(page.getByText("A correction keeps the period of the edition.")).toBeVisible()
  await page.getByRole("button", { name: "Issue…" }).click()
  await page.getByRole("dialog").getByRole("button", { name: "Issue", exact: true }).click()
  await expect(page.getByText(/^Issued on/)).toBeVisible()
  await page.getByRole("combobox", { name: "Edition" }).click()
  await page.getByRole("option", { name: "November 2026", exact: true }).click()
  await expect(page.getByText(/replaced by a later version/)).toBeVisible()
  await page.getByRole("button", { name: "More for this edition" }).click()
  await expect(page.getByRole("menuitem", { name: "Correct this edition…" })).toHaveCount(0)
  expect(mock.prepared).toEqual(["correction"])
  expect(mock.errors).toEqual([])
})

test("covers a quarter, a year or chosen dates, beside the period before or a year earlier", async ({ page }) => {
  const mock = await mockReports(page)
  mock.kept.definition.targets = [{ measure: "energy", figure: "total", group: null, value: 45000, better: "lower", for: "month" }]
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("tab", { name: "Report" }).click()
  const settings = page.getByRole("tabpanel", { name: "Report" })
  const choose = async (field: string, option: string) => {
    await settings.getByRole("combobox", { name: field }).click()
    await page.getByRole("option", { name: option, exact: true }).click()
  }
  await choose("Each edition covers", "A quarter")
  await expect(settings.getByRole("combobox", { name: "Period of this draft" })).toContainText("October to December 2026")
  await choose("Period of this draft", "July to September 2026")
  await choose("Compared with", "The same quarter a year earlier")
  await expect.poll(() => mock.saves.at(-1)).toMatchObject({ starts_on: "2026-07-01", ends_on: "2026-09-30", definition: { period: { unit: "quarter", comparison: "year_before" } } })
  // A target typed for a month is asked again.
  await page.getByRole("button", { name: "Devices and targets" }).click()
  const panel = page.getByRole("dialog", { name: "Devices and targets" })
  await expect(panel.getByText("The report is for a quarter now: enter it again for that.")).toBeVisible()
  await panel.getByLabel("Target for a month").fill("130000")
  await expect(panel.getByLabel("Target for a quarter")).toHaveValue("130000")
  await page.keyboard.press("Escape")

  await choose("Each edition covers", "A year")
  await expect.poll(() => mock.saves.at(-1)).toMatchObject({ starts_on: "2026-01-01", definition: { period: { unit: "year", comparison: "previous" } } })
  // 366 bars are too many: a line of a year begins with weeks.
  expect(mock.saves.at(-1)!.definition.pages.find((one) => one.component === "trend")).toMatchObject({ bucket: "1w" })

  await choose("Each edition covers", "Dates you choose")
  await settings.getByLabel("Last day").fill("2025-12-01")
  await expect(settings.getByRole("alert")).toHaveText("Choose a last day that is not before the first.")
  await settings.getByLabel("First day").fill("2026-11-03")
  await settings.getByLabel("Last day").fill("2026-11-16")
  await expect.poll(() => mock.saves.at(-1)).toMatchObject({ starts_on: "2026-11-03", ends_on: "2026-11-16", definition: { period: { unit: "dates" } } })
  await expect(page.getByText("Draft of 3 to 16 November 2026")).toBeVisible()
  expect(await violations(page)).toEqual([])
  expect(mock.errors).toEqual([])
})

test("fits a phone", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  const mock = await mockReports(page, { state: "issued" })
  mock.kept.next = { starts_on: "2026-12-01", ends_on: "2026-12-31", over: true }
  await page.goto(`${reports}/${reportId}`)
  await expect(page.getByRole("button", { name: "Prepare December 2026" })).toBeVisible()
  await expectPhoneFit(page)
})
