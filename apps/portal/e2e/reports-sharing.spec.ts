import AxeBuilder from "@axe-core/playwright"
import { expect, test, type Page } from "@playwright/test"
import { expectPhoneFit } from "./support/phone-fit"
import { draftId, issuedId, mockReports, reportId, reports } from "./support/reports-mock"

/** Sharing a report, and what its readers see (spec 046, story 5) on mocked API answers. */
const violations = async (page: Page) => {
  await page.evaluate(() => Promise.all(document.getAnimations().filter((one) => one.effect?.getComputedTiming().iterations !== Infinity).map((one) => one.finished.catch(() => null))).then(() => undefined))
  return (await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa"]).analyze()).violations.map((one) => ({ id: one.id, nodes: one.nodes.map((node) => node.target) }))
}
const reader = { may: { view: true, create: false, manage: false }, edit: false }

test("shares a report, told first what readers see", async ({ page }) => {
  const mock = await mockReports(page, { state: "issued" })
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "More for this edition" }).click()
  await page.getByRole("menuitem", { name: "Share…" }).click()
  const dialog = page.getByRole("dialog", { name: /^Share / })
  await expect(dialog.getByText("Readers see every figure in it, including those of devices they cannot open themselves.")).toBeVisible()
  await expect(dialog.getByRole("radio", { name: /Only the people and roles below/ })).toBeChecked()
  await expect(dialog.getByRole("button", { name: "Save sharing" })).toBeDisabled()
  expect(await violations(page)).toEqual([])

  await dialog.getByRole("combobox", { name: "Add people or roles" }).click()
  await page.getByRole("option", { name: /Vik Rao/ }).click()
  await dialog.getByRole("combobox", { name: "Add people or roles" }).click()
  await page.getByRole("option", { name: /Operations/ }).click()
  await dialog.getByRole("combobox", { name: "Access for Operations" }).click()
  await page.getByRole("option", { name: "Can edit" }).click()
  await dialog.getByRole("button", { name: "Save sharing" }).click()
  await expect(dialog).toHaveCount(0)
  await expect(page.getByText("Sharing updated")).toBeVisible()
  expect(mock.shared).toEqual([{ access: "restricted", shares: [{ type: "user", id: 2, level: "view" }, { type: "role", id: 3, level: "edit" }] }])

  // From the list too, where it stands as it was left.
  await page.goto(reports)
  await page.getByRole("button", { name: /^Actions for/ }).click()
  await page.getByRole("menuitem", { name: "Share…" }).click()
  await expect(dialog.getByRole("list", { name: "People and roles with access" }).getByRole("listitem")).toHaveCount(3)
  await dialog.getByRole("radio", { name: /Everyone who can see reports/ }).click()
  await dialog.getByRole("button", { name: "Save sharing" }).click()
  await expect(dialog).toHaveCount(0)
  expect(mock.shared[1].access).toBe("organization")
  expect(mock.errors).toEqual([])
})

test("shares a draft from its editor", async ({ page }) => {
  await mockReports(page)
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "More for this report" }).click()
  await page.getByRole("menuitem", { name: "Share…" }).click()
  await expect(page.getByRole("dialog", { name: /^Share / }).getByText("People who can view see issued editions only.", { exact: false })).toBeVisible()
})

test("a reader finds the report under Reports and reads its issued edition", async ({ page }) => {
  const mock = await mockReports(page, { state: "issued", ...reader })
  await page.goto(reports)
  await expect(page.getByRole("link", { name: "Reports", exact: true }).first()).toBeVisible()
  await expect(page.getByRole("button", { name: "New report" })).toHaveCount(0)
  await expect(page.getByRole("columnheader", { name: "Draft" })).toHaveCount(0)
  await expect(page.getByRole("button", { name: /^Actions for/ })).toHaveCount(0)
  await page.getByRole("link", { name: mock.kept.definition.title }).click()
  await expect(page.getByText(/^Issued on/)).toBeVisible()
  await expect(page.getByRole("list", { name: "Pages" }).getByRole("listitem").first()).toBeVisible()
  await expect(page.getByRole("button", { name: "Download PDF" })).toBeEnabled()
  await page.getByRole("button", { name: "More for this edition" }).click()
  await expect(page.getByRole("menuitem")).toHaveText(["Show the PDF", "Download for PowerPoint"])
  await page.keyboard.press("Escape")
  expect(await violations(page)).toEqual([])
  // An address of a draft leads to what they may read.
  await page.goto(`${reports}/${reportId}/${draftId}`)
  await expect(page.getByText(/^Issued on/)).toBeVisible()
  expect(issuedId).not.toBe(draftId)
  expect(mock.errors).toEqual([])
})

test("a reader is told when nothing is issued yet", async ({ page }) => {
  await mockReports(page, reader)
  await page.goto(`${reports}/${reportId}`)
  await expect(page.getByText("Nothing is issued yet")).toBeVisible()
  await expect(page.getByText(/^Asha Perera shared this report with you/)).toBeVisible()
  expect(await violations(page)).toEqual([])
})

test("sharing and reading fit a phone", async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 })
  await mockReports(page, { state: "issued", shares: [{ type: "user", id: 2, name: "Vik Rao", detail: "vik.rao.of.the.night.shift@manufacturing.example.test", level: "view" }] })
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "More actions" }).click()
  await page.getByRole("button", { name: "More for this edition" }).click()
  await page.getByRole("menuitem", { name: "Share…" }).click()
  await expect(page.getByRole("dialog", { name: /^Share / }).getByRole("button", { name: "Save sharing" })).toBeVisible()
  await expect(page.getByRole("button", { name: "Remove Vik Rao" })).toBeInViewport({ ratio: 1 })
  expect(await page.getByRole("dialog", { name: /^Share / }).evaluate((dialog) => dialog.scrollWidth - dialog.clientWidth)).toBe(0)
  await expectPhoneFit(page)
})
