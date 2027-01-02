import AxeBuilder from "@axe-core/playwright"
import { expect, test, type Page } from "@playwright/test"
import { expectPhoneFit } from "./support/phone-fit"
import { issuedId, mockReports, reportId, reports } from "./support/reports-mock"

/** A report that is prepared by itself (spec 046, story 6), and a daily one, on mocked API answers. */
const violations = async (page: Page) => {
  await page.evaluate(() => Promise.all(document.getAnimations().filter((one) => one.effect?.getComputedTiming().iterations !== Infinity).map((one) => one.finished.catch(() => null))).then(() => undefined))
  return (await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa"]).analyze()).violations.map((one) => ({ id: one.id, nodes: one.nodes.map((node) => node.target) }))
}
const window = (page: Page) => page.getByRole("dialog", { name: "Schedule Operations review" })

test("has a report prepared before a meeting, and stops it", async ({ page }) => {
  const mock = await mockReports(page)
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("tab", { name: "Report", exact: true }).click()
  await expect(page.getByText("Prepared by hand")).toBeVisible()
  await page.getByRole("button", { name: "Schedule…" }).click()
  const dialog = window(page)
  await expect(dialog.getByText("Nothing goes to anybody else", { exact: false })).toBeVisible()
  await expect(dialog.getByRole("listitem")).toHaveCount(3)
  await expect(dialog.getByRole("listitem").first()).toHaveText("December 2026Friday 1 January 2027 at 08:00")
  await expect(dialog.getByText("Public holidays are not known.", { exact: false })).toBeVisible()
  await expect(dialog.getByRole("button", { name: "Stop preparing" })).toHaveCount(0)

  await dialog.getByRole("combobox", { name: "Prepare the draft" }).click()
  await page.getByRole("option", { name: "Before a meeting" }).click()
  const meeting = dialog.getByRole("group", { name: "The meeting" })
  await meeting.getByRole("combobox", { name: "It is on the" }).click()
  await page.getByRole("option", { name: "First" }).click()
  await meeting.getByRole("combobox", { name: "Working days before" }).click()
  await page.getByRole("option", { name: "3", exact: true }).click()
  await expect(dialog.getByText("Where that day comes before the month is over", { exact: false })).toBeVisible()
  await dialog.getByLabel("At", { exact: true }).fill("06:30")
  await expect(dialog.getByRole("listitem").first()).toContainText("at 06:30")
  expect(await violations(page)).toEqual([])
  await dialog.getByRole("button", { name: "Save schedule" }).click()
  await expect(dialog).toHaveCount(0)
  await expect(page.getByText("The next draft is prepared on Friday 1 January 2027 at 06:30")).toBeVisible()
  expect(mock.scheduled).toEqual([{ day: "before_meeting", at_time: "06:30", meeting: { week: "first", weekday: "thursday", working_days_before: 3 } }])
  await expect(page.getByText("Friday 1 January 2027 at 06:30", { exact: true })).toBeVisible()

  // From the menu it opens as it was saved, with nothing to save.
  await page.getByRole("button", { name: "More for this report" }).click()
  await page.getByRole("menuitem", { name: "Schedule…" }).click()
  await expect(dialog.getByRole("combobox", { name: "It is on the" })).toHaveText("First")
  await expect(dialog.getByText("It is prepared as Asha Perera, who gets the emails.", { exact: false })).toBeVisible()
  await expect(dialog.getByRole("button", { name: "Save schedule" })).toBeDisabled()
  await dialog.getByRole("button", { name: "Stop preparing" }).click()
  await expect(page.getByText("Prepared by hand")).toBeVisible()
  expect(mock.scheduled).toHaveLength(2)
  expect(mock.errors).toEqual([])
})

test("starts a paused schedule again from the list", async ({ page }) => {
  const mock = await mockReports(page, { state: "issued" })
  mock.kept.schedule = { day: "first_working_day", meeting: null, at_time: "08:00", timezone: "Europe/London", owner: null, upcoming: [], automatic: false, paused: { code: "drafts", message: "It stopped because 12 drafts of this report wait. Issue or delete some, then start it again." } }
  await page.goto(reports)
  await expect(page.getByRole("columnheader", { name: "Next draft" })).toBeVisible()
  await expect(page.getByRole("cell", { name: "Paused" })).toBeVisible()
  await page.getByRole("button", { name: /^Actions for/ }).click()
  await page.getByRole("menuitem", { name: "Schedule…" }).click()
  const dialog = window(page)
  await expect(dialog.getByText("12 drafts of this report wait", { exact: false })).toBeVisible()
  await expect(dialog.getByText("Next, once you start it again")).toBeVisible()
  expect(await violations(page)).toEqual([])
  await dialog.getByRole("button", { name: "Start again" }).click()
  await expect(page.getByRole("cell", { name: "Fri 1 Jan, 08:00" })).toBeVisible()
  expect(mock.scheduled).toEqual([{ day: "first_working_day", at_time: "08:00" }])
})

test("a list without schedules has no column for them, and a reader no menu", async ({ page }) => {
  await mockReports(page, { state: "issued", may: { view: true, create: false, manage: false }, edit: false })
  await page.goto(reports)
  await expect(page.getByRole("link", { name: "Operations review" })).toBeVisible()
  await expect(page.getByRole("columnheader", { name: "Next draft" })).toHaveCount(0)
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "More for this edition" }).click()
  await expect(page.getByRole("menuitem", { name: "Show the PDF" })).toBeVisible()
  await expect(page.getByRole("menuitem", { name: "Schedule…" })).toHaveCount(0)
})

test("a report of one day compares with the week before and is prepared every day", async ({ page }) => {
  const mock = await mockReports(page)
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("tab", { name: "Report", exact: true }).click()
  await page.getByRole("combobox", { name: "Each edition covers" }).click()
  await page.getByRole("option", { name: "A day", exact: true }).click()
  await expect(page.getByLabel("Period of this draft")).toHaveAttribute("type", "date")
  await expect(page.getByRole("combobox", { name: "Compared with" })).toHaveText("The same weekday a week earlier")
  await page.getByRole("button", { name: "Schedule…" }).click()
  const dialog = window(page)
  await expect(dialog.getByRole("combobox", { name: "Prepare the draft" })).toHaveText("For every day, on the day after")
  const saved = mock.saves.at(-1)!
  expect(saved.definition.period).toEqual({ unit: "day", comparison: "week_before" })
  expect(saved.starts_on).toBe(saved.ends_on)
  await dialog.getByRole("combobox", { name: "Prepare the draft" }).click()
  await page.getByRole("option", { name: "For Monday to Friday, on the day after" }).click()
  await dialog.getByRole("button", { name: "Save schedule" }).click()
  await expect(dialog).toHaveCount(0)
  expect(mock.scheduled).toEqual([{ day: "monday_to_friday", at_time: "08:00" }])
})

test("finds one of many days by typing", async ({ page }) => {
  const mock = await mockReports(page, { state: "issued" })
  mock.kept.before = Array.from({ length: 30 }, (_, i) => {
    const day = `2026-10-${String(i + 1).padStart(2, "0")}`
    return { ...mock.open(), uuid: issuedId.slice(0, -2) + String(10 + i), starts_on: day, ends_on: day }
  })
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("combobox", { name: "Edition" }).click()
  await page.getByPlaceholder("Search edition…").fill("17 october")
  await expect(page.getByRole("option")).toHaveCount(1)
  await page.getByRole("option").click()
  await expect(page).toHaveURL(new RegExp(`${issuedId.slice(0, -2)}26$`))
})

test("fits a phone", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  const mock = await mockReports(page, { state: "issued" })
  mock.kept.schedule = { day: "before_meeting", meeting: { week: "second", weekday: "wednesday", working_days_before: 2 }, at_time: "08:00", timezone: "Europe/London", owner: { user_id: 1, name: "Asha Perera" }, upcoming: [], automatic: false, paused: null }
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "More actions" }).click()
  await page.getByRole("button", { name: "More for this edition" }).click()
  await page.getByRole("menuitem", { name: "Schedule…" }).click()
  await expect(window(page).getByRole("listitem")).toHaveCount(3)
  await expectPhoneFit(page)
  await page.screenshot({ path: `${process.env.STUDIO_ARTIFACTS ?? "test-results"}/schedule-phone.png` })
})
