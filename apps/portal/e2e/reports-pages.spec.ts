import AxeBuilder from "@axe-core/playwright"
import { expect, test, type Page } from "@playwright/test"
import { expectPhoneFit } from "./support/phone-fit"
import { issuedId, mockReports, reportId, reports } from "./support/reports-mock"

/** The pages of a report as pictures: beside the page that is open, in the list and while presenting. */
const violations = async (page: Page) => {
  await page.evaluate(() => Promise.all(document.getAnimations().filter((one) => one.effect?.getComputedTiming().iterations !== Infinity).map((one) => one.finished.catch(() => null))).then(() => undefined))
  return (await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa"]).analyze()).violations.map((one) => ({ id: one.id, nodes: one.nodes.map((node) => node.target) }))
}
const rail = (page: Page) => page.getByRole("navigation", { name: "Pages", exact: true })
const words = (page: Page) => page.getByRole("region", { name: "Words" })

test("the editor shows each page small, and a page is dragged to another place", async ({ page }) => {
  const mock = await mockReports(page)
  await page.goto(`${reports}/${reportId}`)
  const items = rail(page).getByRole("listitem")
  await expect(items).toHaveCount(6)
  await expect(items.first().locator("[data-slot=report-page-picture]")).toBeAttached()
  const order = () => mock.saves.at(-1)?.definition.pages.map((one) => one.id)
  await items.nth(2).dragTo(items.nth(0), { targetPosition: { x: 60, y: 8 } })
  await expect.poll(order).toEqual(["p3", "p1", "p2", "p4", "p5", "about"])
  // The page that was moved is the one that is open.
  await expect(rail(page).getByRole("button").first()).toHaveAttribute("aria-current", "page")
  // Nothing goes after the page about the data, and that page stays where it is.
  await items.nth(0).dragTo(items.nth(5))
  await expect.poll(order).toEqual(["p1", "p2", "p4", "p5", "p3", "about"])
  await expect(items.nth(5)).toHaveAttribute("draggable", "false")
  expect(mock.errors).toEqual([])
})

test("pressing the words on the page goes to where they are written", async ({ page }) => {
  const mock = await mockReports(page)
  mock.kept.texts = { p1: { message: { text: "Energy fell", by: "person", based_on: null, unmatched: [] }, body: { text: "Dryer 2 stood still.", by: "person", based_on: null, unmatched: [] } } }
  await page.goto(`${reports}/${reportId}`)
  const sheet = page.getByRole("article")
  await sheet.getByRole("button", { name: "Energy fell" }).click()
  await expect(words(page).getByLabel("Message")).toBeFocused()
  await sheet.getByText("Dryer 2 stood still.").click()
  await expect(words(page).getByLabel("Explanation")).toBeFocused()
  expect(await violations(page)).toEqual([])
})

test("a page of words takes the width of the page", async ({ page }) => {
  const mock = await mockReports(page)
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "Add a component" }).click()
  await page.getByRole("menuitem", { name: /^Text/ }).click()
  const long = "The chillers now run at night, when power is cheaper, and the lights in the offices follow the people in them. "
  await words(page).getByLabel("Text", { exact: true }).fill(long.repeat(3).trim())
  await expect.poll(() => mock.saves.length).toBeGreaterThan(0)
  const sheet = page.getByRole("article")
  const text = sheet.getByText(/^The chillers now run at night/)
  await expect(text).toBeVisible()
  expect((await text.boundingBox())!.width).toBeGreaterThan((await sheet.boundingBox())!.width * 0.6)
})

test("figures of a page fold, and the one that was added is open", async ({ page }) => {
  await mockReports(page)
  await page.goto(`${reports}/${reportId}`)
  const settings = page.getByRole("tabpanel", { name: "Page" })
  await expect(settings.getByRole("combobox", { name: "Measure" })).toHaveCount(1)
  await settings.getByRole("button", { name: "Add a figure" }).click()
  await expect(settings.getByRole("button", { name: /^Figure 1/ })).toHaveAttribute("aria-expanded", "false")
  await expect(settings.getByRole("button", { name: /^Figure 2/ })).toHaveAttribute("aria-expanded", "true")
  await expect(settings.getByRole("combobox", { name: "Measure" })).toHaveCount(1)
  await settings.getByRole("button", { name: /^Figure 1/ }).click()
  await expect(settings.getByRole("button", { name: /^Figure 1/ })).toHaveAttribute("aria-expanded", "true")
  expect(await violations(page)).toEqual([])
})

test("an issued report has its pages beside it, to go to one", async ({ page }) => {
  await mockReports(page, { state: "issued" })
  await page.goto(`${reports}/${reportId}/${issuedId}`)
  const go = page.getByRole("navigation", { name: "Go to a page" }).getByRole("button")
  await expect(go).toHaveCount(6)
  await expect(go.first()).toHaveAttribute("aria-current", "page")
  await go.nth(3).click()
  await expect(go.nth(3)).toHaveAttribute("aria-current", "page")
  await expect(page.locator("[data-page]").nth(3)).toBeInViewport({ ratio: 0.6 })
  // The last ones never come to the top of the window.
  for (const i of [4, 5]) {
    await go.nth(i).click()
    await expect(page.locator("[data-page]").nth(i)).toBeInViewport({ ratio: 0.9 })
    await expect(go.nth(i)).toHaveAttribute("aria-current", "page")
  }
  // Scrolled by hand, the pictures follow.
  await page.locator("[data-page]").nth(5).hover()
  await page.mouse.wheel(0, -20_000)
  await expect(go.first()).toHaveAttribute("aria-current", "page")
  expect(await violations(page)).toEqual([])
})

test("the list shows first pages when asked, and remembers it", async ({ page }) => {
  await mockReports(page)
  await page.goto(reports)
  await expect(page.getByRole("table", { name: "Reports" })).toBeVisible()
  await expect(page.locator("[data-slot=report-thumb]")).toHaveCount(0)
  await page.getByRole("button", { name: "Show first pages" }).click()
  const covers = page.getByRole("list", { name: "Reports", exact: true })
  await expect(covers.locator("[data-slot=report-page-picture]").first()).toBeAttached()
  expect(await violations(page)).toEqual([])
  await page.reload()
  await expect(covers.getByRole("listitem").first()).toBeVisible()
  await covers.getByRole("button", { name: /^Actions for/ }).first().click()
  await expect(page.getByRole("menuitem", { name: "Share…" })).toBeVisible()
  await page.keyboard.press("Escape")
  await page.getByRole("button", { name: "Show as a list" }).click()
  await expect(page.getByRole("table", { name: "Reports" })).toBeVisible()
  await page.getByRole("button", { name: "Show first pages" }).click()
  await covers.getByRole("link").first().click()
  await expect(page.getByLabel("Title of the report")).toBeVisible()
})

test("while presenting, all pages lead to the one somebody asks about", async ({ page }) => {
  await mockReports(page, { state: "issued" })
  await page.goto(`${reports}/${reportId}/${issuedId}`)
  await page.getByRole("button", { name: "Present" }).click()
  const screen = page.getByRole("dialog", { name: "Operations review, full screen" })
  await expect(screen.getByText("Page 1 of 6").first()).toBeVisible()
  await page.keyboard.press("g")
  const all = screen.getByRole("list", { name: "All pages" }).getByRole("button")
  await expect(all).toHaveCount(6)
  await expect(all.first()).toBeFocused()
  expect((await new AxeBuilder({ page }).include('[aria-label$="full screen"]').withTags(["wcag2a", "wcag2aa"]).analyze()).violations.map((one) => one.id)).toEqual([])
  await all.nth(3).click()
  await expect(all).toHaveCount(0)
  await expect(screen.getByText("Page 4 of 6").first()).toBeVisible()
  // The keys of a remote arrive again.
  await page.keyboard.press("PageDown")
  await expect(screen.getByText("Page 5 of 6").first()).toBeVisible()
})

test.describe("on a phone", () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true })
  test("first pages and all pages fit", async ({ page }) => {
    const mock = await mockReports(page)
    await page.goto(reports)
    await page.getByRole("button", { name: "Show first pages" }).click()
    await expect(page.locator("[data-slot=report-page-picture]").first()).toBeAttached()
    await expectPhoneFit(page)
    mock.kept.issued = true
    await page.goto(`${reports}/${reportId}`)
    await page.getByRole("button", { name: "Present" }).click()
    await page.getByRole("button", { name: "All pages" }).click()
    await expect(page.getByRole("list", { name: "All pages" }).getByRole("button")).toHaveCount(6)
    await expectPhoneFit(page)
  })
})
