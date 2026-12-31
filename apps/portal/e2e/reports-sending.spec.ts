import AxeBuilder from "@axe-core/playwright"
import { expect, test, type Page } from "@playwright/test"
import { expectPhoneFit } from "./support/phone-fit"
import { mockReports, org, reportId, reports } from "./support/reports-mock"

/** Reports sent by email, by a person and by themselves (spec 046, story 6), on mocked API answers. */
const violations = async (page: Page) => {
  await page.evaluate(() => Promise.all(document.getAnimations().filter((one) => one.effect?.getComputedTiming().iterations !== Infinity).map((one) => one.finished.catch(() => null))).then(() => undefined))
  return (await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa"]).analyze()).violations.map((one) => ({ id: one.id, nodes: one.nodes.map((node) => node.target) }))
}
const picture = (page: Page, name: string) => page.screenshot({ path: `${process.env.STUDIO_ARTIFACTS ?? "test-results"}/sending-${name}.png` })
const asha = { user: { user_id: 1, name: "Asha Perera" }, email: null, stopped: false, reached: true }
const vik = { user: { user_id: 2, name: "Vik Rao" }, email: null, stopped: false, reached: true }

test("chooses who gets it, and issues and sends in one step", async ({ page }) => {
  const mock = await mockReports(page)
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "More for this report" }).click()
  await page.getByRole("menuitem", { name: "Who gets it by email…" }).click()
  const people = page.getByRole("dialog", { name: "Who gets Operations review by email" })
  await expect(people.getByText("Nobody yet.", { exact: false })).toBeVisible()
  await expect(people.getByText("Only members can be added.", { exact: false })).toBeVisible()
  await expect(people.getByRole("button", { name: "Save" })).toBeDisabled()
  await people.getByRole("combobox", { name: "Add a member" }).click()
  await page.getByRole("option", { name: /Vik Rao/ }).click()
  await expect(people.getByRole("list", { name: "People who get it" }).getByRole("listitem")).toHaveCount(1)
  await people.getByRole("button", { name: "Save" }).click()
  await expect(people).toHaveCount(0)
  expect(mock.listed).toEqual([[{ user_id: 2 }]])
  // They could not open it yet, which is said at once.
  await expect(page.getByText("Share the report with Vik Rao too, or they get nothing", { exact: false })).toBeVisible()

  mock.kept.recipients = [asha, vik]
  await page.getByRole("button", { name: "Issue…" }).click()
  const issue = page.getByRole("dialog", { name: "Issue November 2026" })
  await expect(issue.getByRole("checkbox", { name: "Email it to the 2 people who get it" })).toBeChecked()
  expect(await violations(page)).toEqual([])
  await picture(page, "issue")
  await issue.getByRole("button", { name: "Issue and send" }).click()
  await expect(page.getByText("by Asha Perera", { exact: false }).first()).toBeVisible()
  expect(mock.sends()).toBe(1)
  expect(mock.errors).toEqual([])
})

test("issues without sending", async ({ page }) => {
  const mock = await mockReports(page)
  mock.kept.recipients = [asha]
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "Issue…" }).click()
  const issue = page.getByRole("dialog", { name: "Issue November 2026" })
  await issue.getByRole("checkbox", { name: "Email it to the 1 person who gets it" }).uncheck()
  await issue.getByRole("button", { name: "Issue", exact: true }).click()
  await expect(page.getByText("by Asha Perera", { exact: false }).first()).toBeVisible()
  expect(mock.sends()).toBe(0)
})

test("shows what became of each email, and sends to who has not had it", async ({ page }) => {
  const mock = await mockReports(page, { state: "issued" })
  mock.kept.recipients = [asha, vik]
  mock.kept.deliveries = [
    { user: vik.user, email: null, status: "failed", error: "cannot_open", sent_at: null, sent_by: asha.user },
    { user: null, email: "plant@example.com", status: "uncertain", error: null, sent_at: null, sent_by: asha.user },
  ]
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "More for this edition" }).click()
  await page.getByRole("menuitem", { name: "Send by email…" }).click()
  const dialog = page.getByRole("dialog", { name: "Send November 2026" })
  await expect(dialog.getByText("They cannot open the report.", { exact: false })).toBeVisible()
  await expect(dialog.getByText("It was interrupted while it was sent", { exact: false })).toBeVisible()
  await expect(dialog.getByText("2 people have not had this version.")).toBeVisible()
  expect(await violations(page)).toEqual([])
  await picture(page, "results")
  await dialog.getByRole("button", { name: "Send to 2 people" }).click()
  await expect(dialog.getByText("Sent Wed 2 Dec, 09:05")).toHaveCount(2)
  await expect(dialog.getByText("Everybody who gets this report has had this version", { exact: false })).toBeVisible()
  await expect(dialog.getByRole("button", { name: "Send", exact: true })).toBeDisabled()
  // To the people and back.
  await dialog.getByRole("button", { name: "Choose who gets it…" }).click()
  const people = page.getByRole("dialog", { name: "Who gets Operations review by email" })
  await people.getByRole("button", { name: "Cancel" }).click()
  await expect(dialog).toBeVisible()
  expect(mock.errors).toEqual([])
})

test("adds somebody without an account where the organization allows it", async ({ page }) => {
  const mock = await mockReports(page, { state: "issued", may: { view: true, create: true, manage: true } })
  await page.goto(`/organizations/${org}/settings/general`)
  const allow = page.getByRole("switch", { name: "Also send reports to people without an account" })
  await expect(allow).not.toBeChecked()
  await allow.click()
  await expect(allow).toBeChecked()
  await expect(page.getByText("Reports can be emailed to people without an account")).toBeVisible()
  await allow.scrollIntoViewIfNeeded()
  await picture(page, "setting")

  await page.goto(reports)
  await page.getByRole("button", { name: /^Actions for/ }).click()
  await page.getByRole("menuitem", { name: "Who gets it by email…" }).click()
  const people = page.getByRole("dialog", { name: "Who gets Operations review by email" })
  const address = people.getByLabel("Add somebody without an account")
  await address.fill("no address")
  await people.getByRole("button", { name: "Add", exact: true }).click()
  await expect(people.getByText("Enter one email address.")).toBeVisible()
  await address.fill("Plant@Example.com")
  await address.press("Enter")
  await expect(people.getByText("No account, gets the PDF")).toBeVisible()
  await expect(address).toHaveValue("")
  expect(await violations(page)).toEqual([])
  await picture(page, "people")
  await people.getByRole("button", { name: "Save" }).click()
  await expect(people).toHaveCount(0)
  expect(mock.listed).toEqual([[{ email: "plant@example.com" }]])
})

test("a schedule sends without review once a person issued an edition", async ({ page }) => {
  const mock = await mockReports(page)
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "More for this report" }).click()
  await page.getByRole("menuitem", { name: "Schedule…" }).click()
  const dialog = page.getByRole("dialog", { name: "Schedule Operations review" })
  await expect(dialog.getByRole("radio", { name: /Send it without review/ })).toBeDisabled()
  await expect(dialog.getByText("Issue an edition yourself first", { exact: false })).toBeVisible()
  await dialog.getByRole("button", { name: "Cancel" }).click()

  mock.kept.issued = true
  mock.kept.recipients = [asha]
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "More for this edition" }).click()
  await page.getByRole("menuitem", { name: "Schedule…" }).click()
  await dialog.getByRole("radio", { name: /Send it without review/ }).click()
  await expect(dialog.getByRole("listitem")).toHaveCount(3)
  await expect(dialog.getByText("Nobody gets this report by email yet.", { exact: false })).toHaveCount(0)
  expect(await violations(page)).toEqual([])
  await picture(page, "schedule")
  await dialog.getByRole("button", { name: "Save schedule" }).click()
  await expect(page.getByText("The next edition is sent on Friday 1 January 2027 at 08:00")).toBeVisible()
  expect(mock.scheduled).toEqual([{ day: "first_working_day", at_time: "08:00", automatic: true }])
})

test("a schedule without anybody to send to says so", async ({ page }) => {
  const mock = await mockReports(page)
  mock.kept.issued = true
  // Whoever stopped the emails is nobody to send to.
  mock.kept.recipients = [{ ...asha, stopped: true }]
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "More for this edition" }).click()
  await page.getByRole("menuitem", { name: "Schedule…" }).click()
  const dialog = page.getByRole("dialog", { name: "Schedule Operations review" })
  await dialog.getByRole("radio", { name: /Send it without review/ }).click()
  await expect(dialog.getByText("Nobody gets this report by email yet.", { exact: false })).toBeVisible()
  await expect(dialog.getByRole("listitem")).toHaveCount(3)
  expect(await violations(page)).toEqual([])
  await picture(page, "schedule-nobody")
  await dialog.getByRole("button", { name: "Save schedule" }).click()
  await expect(page.getByText("The next edition is issued on Friday 1 January 2027 at 08:00")).toBeVisible()
})

test("says when it cannot tell who gets it", async ({ page }) => {
  const mock = await mockReports(page)
  mock.kept.recipients = [asha]
  let broken = true
  await page.route("**/recipients", (route) => (broken ? route.fulfill({ status: 422, json: { message: "Not now." } }) : route.fallback()))
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "Issue…" }).click()
  const issue = page.getByRole("dialog", { name: "Issue November 2026" })
  await expect(issue.getByText("who gets it by email", { exact: false })).toBeVisible()
  await picture(page, "issue-unknown")
  broken = false
  await issue.getByRole("button", { name: /Retry|Try again/ }).click()
  await expect(issue.getByRole("checkbox", { name: "Email it to the 1 person who gets it" })).toBeChecked()
})

test("a draft that was not sent says why, in the list and on the draft", async ({ page }) => {
  const mock = await mockReports(page)
  mock.kept.held = { code: "low_coverage", message: "Dryer 1's Energy has readings for 62.0% of November." }
  await page.goto(reports)
  await expect(page.getByText("Not sent: Dryer 1's Energy has readings for 62.0% of November.")).toBeVisible()
  await picture(page, "list")
  await page.getByRole("link", { name: "Operations review" }).click()
  await expect(page.getByRole("note")).toContainText("Not sent by itself")
  expect(await violations(page)).toEqual([])
  await picture(page, "held")
})

test("a reader sees that nobody reviewed it, and stops the emails", async ({ page }) => {
  const mock = await mockReports(page, { state: "issued", may: { view: true, create: false, manage: false }, edit: false })
  mock.kept.automatic = true
  mock.kept.own = { listed: true, stopped: false }
  await page.goto(`${reports}/${reportId}`)
  await expect(page.getByText("without review, on the schedule of Asha Perera", { exact: false })).toBeVisible()
  const menu = page.getByRole("button", { name: "More for this edition" })
  await menu.click()
  await expect(page.getByRole("menuitem", { name: "Send by email…" })).toHaveCount(0)
  await page.getByRole("menuitem", { name: "Stop emails" }).click()
  await expect(page.getByText("You get no more emails of this report")).toBeVisible()
  await menu.click()
  await page.getByRole("menuitem", { name: "Get its emails again" }).click()
  await expect(page.getByText("You get this report by email again")).toBeVisible()
})

test("the link in an email stops nothing until the person says so", async ({ page }) => {
  let stopped = false
  await page.route("**/api/v1/report-emails/*", (route) => {
    if (route.request().url().endsWith("/gone")) return route.fulfill({ status: 404, json: { message: "" } })
    stopped ||= route.request().method() === "POST"
    return route.fulfill({ json: { data: { title: "Operations review", organization: "Example Foods", stopped } } })
  })
  await page.goto("/report-emails/abc")
  await expect(page.getByRole("heading", { name: "Stop these emails?" })).toBeVisible()
  expect(stopped).toBe(false)
  expect(await violations(page)).toEqual([])
  await picture(page, "stop")
  await page.getByRole("button", { name: "Stop these emails" }).click()
  await expect(page.getByRole("heading", { name: "You get no more of these emails" })).toBeVisible()
  await page.goto("/report-emails/gone")
  await expect(page.getByRole("heading", { name: "This link leads nowhere" })).toBeVisible()
})

test("fits a phone", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  const mock = await mockReports(page, { state: "issued" })
  mock.kept.outside = true
  mock.kept.recipients = [asha, { ...vik, reached: false }, { user: null, email: "operations.manager.of.the.second.plant@example.com", stopped: true, reached: true }]
  await page.goto(`${reports}/${reportId}`)
  await page.getByRole("button", { name: "More actions" }).click()
  await page.getByRole("button", { name: "More for this edition" }).click()
  await page.getByRole("menuitem", { name: "Send by email…" }).click()
  await page.getByRole("button", { name: "Choose who gets it…" }).click()
  await expect(page.getByRole("list", { name: "People who get it" }).getByRole("listitem")).toHaveCount(3)
  await expectPhoneFit(page)
  await picture(page, "phone")
})
