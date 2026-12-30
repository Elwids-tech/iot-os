import AxeBuilder from "@axe-core/playwright"
import { expect, test } from "@playwright/test"
import { expectPhoneFit } from "./support/phone-fit"
import { issuedId, mockReports, reportId, reports } from "./support/reports-mock"

/** A report full screen in the meeting (spec 046, FR-048). */
test("is shown page by page with a keyboard or a presenter's remote, and needs no connection", async ({ page }) => {
  const mock = await mockReports(page, { state: "issued" })
  await page.goto(`${reports}/${reportId}/${issuedId}`)
  await page.getByRole("button", { name: "Present" }).click()
  const screen = page.getByRole("dialog", { name: "Operations review, full screen" })
  await expect(screen.getByText("Page 1 of 6").first()).toBeVisible()
  await expect(screen.getByText("Draft", { exact: true })).toHaveCount(0)
  // The room has no network from here on.
  mock.kept.online = false
  await page.keyboard.press("PageDown")
  await expect(screen.getByText("Page 2 of 6").first()).toBeVisible()
  // A group opens to its devices while it is shown.
  await screen.getByRole("button", { name: /Compressed air/ }).click()
  await expect(screen.getByText("Compressor 2").first()).toBeVisible()
  expect((await new AxeBuilder({ page }).include('[aria-label$="full screen"]').withTags(["wcag2a", "wcag2aa"]).analyze()).violations.map((one) => one.id)).toEqual([])
  await page.keyboard.press("ArrowRight")
  await expect(screen.getByText("Page 3 of 6").first()).toBeVisible()
  await page.keyboard.press("PageUp")
  await expect(screen.getByText("Page 2 of 6").first()).toBeVisible()
  await page.keyboard.press("End")
  await expect(screen.getByText("Page 6 of 6").first()).toBeVisible()
  await expect(screen.getByRole("button", { name: "Next page" })).toBeDisabled()
  await screen.getByRole("button", { name: "Close" }).click()
  await expect(screen).toHaveCount(0)
  expect(mock.errors).toEqual([])
})

test("says that a draft is one", async ({ page }) => {
  await mockReports(page)
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "Present" }).click()
  await expect(page.getByRole("dialog", { name: "Operations review, full screen" }).getByText("Draft", { exact: true })).toBeVisible()
  await page.keyboard.press("Escape")
  await expect(page.getByRole("dialog")).toHaveCount(0)
})

test.describe("on a phone", () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true })
  test("stacks each page", async ({ page }) => {
    await mockReports(page, { state: "issued" })
    await page.goto(`${reports}/${reportId}/${issuedId}`)
    await page.getByRole("button", { name: "Present" }).click()
    const screen = page.getByRole("dialog", { name: "Operations review, full screen" })
    await screen.getByRole("button", { name: "Next page" }).click()
    await expect(screen.getByText("Page 2 of 6").first()).toBeVisible()
    await expectPhoneFit(page)
  })
})
