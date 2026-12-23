import { test, expect, type Page } from "@playwright/test"
import AxeBuilder from "@axe-core/playwright"
import type { Dashboard, HelpNews, HelpTour } from "@iot-os/api-client"
import { mockAssistant, mockRun, openConversation } from "./assistant-mock"

// Being shown where to do it, and what is new on a page (spec 045 US6, FR-035 to FR-037).
const org = "08b842d4-dbe9-44b7-a82f-8409bf31401a"
const base = `/organizations/${org}`
const board = "d0000000-0000-4000-8000-000000000001"

const step = (control: string, text: string, done: "click" | "visit" | "manual", more = {}) => ({ page: "dashboards.workspace", control, text, done, needs: null, ...more })
const share: HelpTour = {
  id: "dashboards.share",
  title: "Share a dashboard",
  steps: [
    step("dashboard.share", "Choose Share.", "click"),
    step("dashboard.share.access", "Choose who can open it.", "manual"),
    step("dashboard.share.people", "Add a person or a role.", "manual"),
    step("dashboard.share.save", "Save the sharing.", "click"),
  ],
}

async function setup(page: Page, { tour = share, about = true, news = [] as HelpNews[] } = {}) {
  const errors: string[] = []
  page.on("pageerror", (error) => errors.push(error.message))
  page.on("console", (message) => {
    if (message.type() === "error" && !message.text().includes("Failed to load resource")) errors.push(message.text())
  })
  const context = {
    uuid: org, name: "Acme", slug: "acme",
    capabilities: { devices: { view: true, manage: true }, dashboards: { view: true, create: true, manage: false }, features: {} },
  }
  const dashboard: Dashboard = {
    uuid: board, name: "Pump room", access: "restricted", abilities: { edit: true, share: true, delete: true }, widgets: [], layouts: {},
    defaults: { range: { mode: "relative", preset: "24h" }, timezone: "utc", refresh: 0 },
    revision: 1, tags: [], folder: null, starred: false, last_viewed_at: null, created_by: 1, created_by_name: "Operator", updated_by_name: null,
    created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z",
  }
  /** Everything the page asked to change. */
  const writes: string[] = []
  await page.route("**/api/**", (route) => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    const json = (value: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(value) })
    if (request.method() !== "GET") writes.push(`${request.method()} ${path.replace(/^.*?\/organizations\/[^/]+/, "")}`)
    if (path === "/api/v1/me")
      return json({
        data: { id: 1, name: "Operator", email: "operator@example.test", email_verified_at: "2026-01-01", capabilities: { platform_administration: false }, organizations: [context] },
      })
    if (path.endsWith("/context")) return json({ data: context })
    if (path.endsWith("/overview"))
      return json({
        data: {
          generated_at: new Date().toISOString(), devices: { total: 1, online: 1, offline: 0, stale: 0, unknown: 0 },
          alerts: { active: 0, unacknowledged: 0, latest_active: [] }, automations: { active: 0, failed: 0, suspended: 0 }, discovery: { pending: 0 },
        },
      })
    if (path.endsWith("/seen")) return route.fulfill({ status: 204 })
    if (path.endsWith("/dashboard-share-targets")) return json({ data: { roles: [], users: [] } })
    if (path.endsWith("/access")) return json({ data: { access: "restricted", owner: { id: 1, name: "Operator" }, shares: [] } })
    if (path.endsWith("/dashboards")) return json({ data: [dashboard] })
    if (path.endsWith(`/dashboards/${board}`)) return json({ data: dashboard })
    return json({ data: [], meta: { total: 0, current_page: 1, last_page: 1 } })
  })
  const subjects = about ? [{ id: "s-1", kind: "dashboard", target: { uuid: board, name: "Pump room" }, removed: false, allowed: true, last_used_at: "2026-12-01T00:00:00Z" }] : []
  await mockAssistant(page, {
    conversations: [{ id: "c-1", title: "Sharing", runs: [mockRun("r-1", "How do I share this?", "1. Open **Share**.", { tour } as object)], detail: () => (about ? { subjects } : {}) }],
  })
  await page.unroute("**/help/page**")
  await page.route("**/help/page**", (route) =>
    route.fulfill({ contentType: "application/json", body: JSON.stringify({ data: { key: "dashboards", title: "Dashboards", overview: "dashboards", articles: [], news } }) }),
  )
  await page.route("**/help/articles/**", (route) =>
    route.fulfill({
      contentType: "application/json",
      body: JSON.stringify({
        data: {
          slug: "dashboards", title: "Build and use dashboards", summary: "", section: "Dashboards", contexts: [], revision: 3, questions: [],
          chunks: [{ id: "purpose", title: "Purpose", html: "<p>Panels in one view.</p>" }], tours: [share],
        },
      }),
    }),
  )
  return { errors, writes }
}
const marker = (page: Page, number: number, of = 4) => page.getByRole("region", { name: `Step ${number} of ${of}` })
const marked = (page: Page) => page.locator("[data-guide-marked]")
const offer = async (page: Page, from = "devices") => {
  await page.goto(`${base}/${from}`)
  const assistant = await openConversation(page, "Sharing")
  await expect(assistant.getByText("I open the page and mark each control. You do each step.")).toBeVisible()
  return assistant
}
const settled = (page: Page) =>
  page.evaluate(() => Promise.all(document.getAnimations().map((one) => one.finished.catch(() => null)))).catch(() => null)

test("a tour opens the page, marks each control in turn, and presses none of them", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const { errors, writes } = await setup(page)
  const assistant = await offer(page)
  await assistant.getByRole("button", { name: "Show me" }).click()
  await expect(page).toHaveURL(new RegExp(`/dashboards/${board}`))
  await expect(marker(page, 1)).toContainText("Choose Share.")
  await expect(marked(page)).toHaveText("Share")
  // The conversation stays beside the page and follows the steps.
  await expect(assistant.getByText("Step 1 of 4", { exact: true })).toBeVisible()
  await expect(page.getByRole("dialog")).toHaveCount(0)
  await settled(page)
  expect((await new AxeBuilder({ page }).analyze()).violations.map((one) => one.id)).toEqual([])

  await page.getByRole("main").getByRole("button", { name: "Share" }).click()
  const dialog = page.getByRole("dialog", { name: "Share Pump room" })
  await expect(marker(page, 2)).toContainText("Choose who can open it.")
  await expect(marked(page)).toContainText("Who can open it")
  // Pressing the marker is not pressing outside the dialog.
  await marker(page, 2).getByRole("button", { name: "Next" }).click()
  await expect(dialog).toBeVisible()
  await expect(marked(page)).toContainText("Add people or roles")
  await marker(page, 3).getByRole("button", { name: "Next" }).click()
  await expect(marked(page)).toHaveText("Save sharing")
  await marker(page, 4).getByRole("button", { name: "Finish" }).click()
  await expect(marked(page)).toHaveCount(0)
  await expect(dialog).toBeVisible()
  expect(writes.filter((one) => !one.includes("/assistant/"))).toEqual([])
  expect(errors).toEqual([])
})

test("steps go over two pages, and a control that is not there is only written", async ({ page }) => {
  const tour = { ...share, steps: [step("dashboards.nothing", "Open the dashboard.", "visit", { page: "dashboards" }), share.steps[0]] }
  const { errors } = await setup(page, { tour, about: false })
  const assistant = await offer(page)
  await assistant.getByRole("button", { name: "Show me" }).click()
  await expect(page).toHaveURL(/\/dashboards$/)
  await expect(marker(page, 1, 2)).toContainText("This control is not on the page right now.")
  await expect(marked(page)).toHaveCount(0)
  await page.getByRole("main").getByRole("link", { name: /Pump room/ }).first().click()
  await expect(marker(page, 2, 2)).toContainText("Choose Share.")
  await expect(marked(page)).toHaveText("Share")
  // Leaving the page is the person's choice: they are not pulled back.
  await page.getByRole("link", { name: "Alerts", exact: true }).click()
  await expect(marker(page, 2, 2)).toContainText("This step is on another page.")
  await page.waitForTimeout(1000)
  await expect(page).toHaveURL(/\/alerts/)
  await marker(page, 2, 2).getByRole("button", { name: "Take me there" }).click()
  await expect(page.getByText("Open the dashboard you mean.")).toBeVisible()
  expect(errors).toEqual([])
})

test("a person without the permission is told which one, and nothing is marked", async ({ page }) => {
  const tour = { ...share, steps: [{ ...share.steps[0], needs: "create dashboards" }, ...share.steps.slice(1)] }
  await setup(page, { tour })
  const assistant = await offer(page)
  await assistant.getByRole("button", { name: "Show me" }).click()
  await expect(marker(page, 1)).toContainText("You need permission to create dashboards for this. Ask an administrator of Acme.")
  await expect(marked(page)).toHaveCount(0)
  await expect(page).toHaveURL(/\/devices/)
  await marker(page, 1).getByRole("button", { name: "Stop" }).click()
  await expect(marker(page, 1)).toHaveCount(0)
})

test("the keyboard alone follows and leaves a tour, with motion reduced", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" })
  await page.setViewportSize({ width: 1440, height: 900 })
  await setup(page)
  const assistant = await offer(page)
  await assistant.getByRole("button", { name: "Show me" }).focus()
  await page.keyboard.press("Enter")
  await expect(marker(page, 1)).toBeVisible()
  await expect(page.getByRole("main").getByRole("button", { name: "Share" })).toBeFocused()
  await page.keyboard.press("Enter")
  await expect(marker(page, 2)).toBeVisible()
  // Next can be reached from the dialog.
  const next = marker(page, 2).getByRole("button", { name: "Next" })
  for (let n = 0; n < 15 && !(await next.evaluate((one) => one === document.activeElement)); n++) await page.keyboard.press("Tab")
  await expect(next).toBeFocused()
  await page.keyboard.press("Enter")
  await expect(marker(page, 3)).toBeVisible()
  // Escape leaves the tour first, then what is under it.
  await page.keyboard.press("Escape")
  await expect(marker(page, 3)).toHaveCount(0)
  await expect(marked(page)).toHaveCount(0)
  await expect(page.getByRole("dialog", { name: "Share Pump room" })).toBeVisible()
  await page.keyboard.press("Escape")
  await expect(page.getByRole("dialog", { name: "Share Pump room" })).toHaveCount(0)
  await expect(assistant).toBeVisible()
})

test("what is new on a page waits in the panel until it is opened or dismissed", async ({ page }) => {
  const item = (id: string, title: string, tour: HelpTour | null) => ({ id, title, text: "What it does.", guide: "dashboards", tour })
  const { writes, errors } = await setup(page, { news: [item("n-1", "Share with a role", share), item("n-2", "One assistant", null)] })
  await page.goto(`${base}/dashboards/${board}`)
  // It never interrupts: nothing shows before the panel is opened.
  await expect(page.getByRole("main").getByRole("button", { name: "Share" })).toBeVisible()
  await expect(page.getByText("Share with a role")).toHaveCount(0)
  await page.getByRole("button", { name: "Help" }).first().click()
  const fresh = page.getByRole("region", { name: "New on this page" })
  await expect(page.getByRole("tab", { name: "This page 2 new" })).toBeVisible()
  await settled(page)
  expect((await new AxeBuilder({ page }).analyze()).violations.map((one) => one.id)).toEqual([])
  await fresh.getByRole("listitem").filter({ hasText: "One assistant" }).getByRole("button", { name: "Dismiss" }).click()
  await expect(fresh.getByText("One assistant")).toHaveCount(0)
  await fresh.getByRole("button", { name: "Show me" }).click()
  await expect(marker(page, 1)).toBeVisible()
  await expect(fresh).toHaveCount(0)
  expect(writes).toEqual(["POST /help/news/n-2/seen", "POST /help/news/n-1/seen"])
  expect(errors).toEqual([])
})

test("on a phone the panel gives way to the page and its marker", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await setup(page)
  await page.goto(`${base}/assistant/c-1`)
  await page.getByRole("button", { name: "Show me" }).click()
  await expect(page).toHaveURL(new RegExp(`/dashboards/${board}`))
  await expect(marked(page)).toBeVisible()
  await expect(marker(page, 1)).toContainText("Choose Share.")
  await expect(page.getByRole("dialog")).toHaveCount(0)
  const box = (await marker(page, 1).boundingBox())!
  expect(box.x).toBeGreaterThanOrEqual(0)
  expect(box.x + box.width).toBeLessThanOrEqual(390)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)
})
