import { test, expect, type Page } from "@playwright/test"
import AxeBuilder from "@axe-core/playwright"
import { expectPhoneFit } from "./support/phone-fit"

/*
 * Moving around on a phone (spec 056, US1): the tab bar, what a tab remembers, back, and the
 * menu with everything that is not a tab.
 */

const org = "33b842d4-dbe9-44b7-a82f-8409bf31401a"
const other = "44b842d4-dbe9-44b7-a82f-8409bf31401b"
const at = `/organizations/${org}`
const device = (number: number) => `33333333-3333-4333-8333-${String(number).padStart(12, "0")}`
const now = () => new Date().toISOString()

const everything = {
  devices: { view: true, manage: true, activate: true, connections: false, command: false },
  dashboards: { view: true, create: true, manage: true },
  reports: { view: true, create: true },
  entities: { view: true, manage: true },
  device_profiles: { create: true, update: true },
  features: { device_adapters: true },
}
type Options = { capabilities?: Record<string, unknown>; waiting?: number; assistant?: boolean; organizations?: number; devices?: number }

async function setup(page: Page, { capabilities = everything, waiting = 0, assistant = true, organizations = 1, devices = 40 }: Options = {}) {
  const errors: string[] = []
  page.on("pageerror", (error) => errors.push(error.message))
  page.on("console", (message) => {
    if (message.type() === "error" && !message.text().includes("Failed to load resource")) errors.push(message.text())
  })
  const contexts = [
    { uuid: org, name: "Acme Plant Operations", slug: "acme", capabilities },
    { uuid: other, name: "Northstar", slug: "northstar", capabilities },
  ].slice(0, organizations)
  const user = {
    id: 1, name: "Manager", email: "manager@example.test", email_verified_at: "2026-01-01", is_super_admin: false,
    capabilities: { platform_administration: false, billing_accounts: true }, organizations: contexts,
  }
  const list = Array.from({ length: devices }, (_, index) => ({
    uuid: device(index), code: `meter-${index}`, name: `Meter ${index}`, lifecycle: "active", presence: "online", deployment_status: "applied",
    last_seen_at: now(), profile: { uuid: device(900), name: "Energy meter", revision: 1 }, diagnostic: null, operation: null, candidate: null, configurations: [],
  }))
  await page.route("**/sanctum/**", (route) => route.fulfill({ status: 204 }))
  await page.route("**/api/**", (route) => {
    const url = new URL(route.request().url())
    const path = url.pathname.replace(/^\/api\/v1\/organizations\/[^/]+/, "")
    const json = (data: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) })
    if (url.pathname === "/api/v1/me") return json({ data: user })
    if (path === "/context") return json({ data: contexts.find((one) => url.pathname.includes(one.uuid)) })
    if (path === "/overview")
      return json({
        data: {
          devices: { active: devices, online: devices, offline: 0, unknown: 0, registered: 0, deactivated: 0, silent: 0 },
          alerts: { active: waiting, active_unacknowledged: waiting, unacknowledged: waiting, last_24_hours: 0, latest_active: [] },
          automations: { applied: 0 }, discovery: { pending: 4 }, commands: { uncertain: 0, recent: [] },
        },
      })
    if (path === "/alert-notifications/summary") return json({ data: { unread: 0, newest_unread_activation_id: null, waiting } })
    if (path === "/assistant/settings")
      return json({
        data: {
          enabled: assistant, provider: { id: "openai", label: "OpenAI" }, kinds: { general: true, automation: true, profile: true, onboarding: true, dashboard: true, report: true },
          readings: { enabled: false, may_change: false }, supported_extensions: [], max_file_bytes: 1000,
        },
      })
    if (path === "/devices") return json({ data: list, meta: { current_page: 1, last_page: 1, per_page: 50, total: list.length } })
    const one = list.find((item) => path === `/devices/${item.uuid}`)
    if (one) return json({ data: one })
    if (path === "/help/page") return json({ data: { title: "Device", articles: [], news: [], overview: "basics" } })
    if (path.startsWith("/help/articles/"))
      return json({ data: { slug: "basics", title: "Alerts", summary: "What they are.", section: "Start", contexts: [], revision: 1, questions: [], chunks: [], tours: [] } })
    return json({ data: [], meta: { current_page: 1, last_page: 1, total: 0, unread: 0 } })
  })
  return { errors }
}

const tabs = (page: Page) => page.getByRole("navigation", { name: "Main", exact: true })
const tab = (page: Page, name: string | RegExp) => tabs(page).getByRole("link", { name })
const menu = (page: Page) => page.getByRole("dialog", { name: "Menu", exact: true })
const header = (page: Page) => page.locator('[data-slot="page-header"]')
const settled = (page: Page) => page.evaluate(() => Promise.allSettled(document.getAnimations().filter((one) => one.effect?.getTiming().iterations !== Infinity).map((one) => one.finished)))

test.use({ viewport: { width: 390, height: 844 } })

test("each tab opens its screen, says which one is open, and Alerts counts what waits for me", async ({ page }) => {
  const { errors } = await setup(page, { waiting: 120 })
  await page.goto(`${at}/home`)
  await expect(tabs(page).getByRole("link")).toHaveText([/Home/, /Alerts/, /Devices/, /Dashboards/, /Assistant/])
  // Nothing of the side menu is on a phone.
  await expect(page.getByRole("button", { name: "Toggle Sidebar" })).toHaveCount(0)
  await expect(tab(page, "Alerts, more than 99 waiting for you")).toContainText("99+")
  for (const [name, path] of [["Alerts", "alerts"], ["Devices", "devices"], ["Dashboards", "dashboards"], ["Assistant", "assistant"], ["Home", "home"]] as const) {
    await tab(page, new RegExp(`^${name}`)).click()
    await expect(page).toHaveURL(new RegExp(`${at}/${path}$`))
    await expect(tabs(page).locator("[aria-current=page]")).toHaveText(new RegExp(name))
    await expect(tabs(page)).toBeInViewport({ ratio: 1 })
  }
  expect(errors).toEqual([])
})

test("a tab comes back to the same screen at the same place, and its own tap leads out of it", async ({ page }) => {
  const { errors } = await setup(page)
  await page.goto(`${at}/devices?search=meter`)
  await expect(page.getByRole("link", { name: "Meter 39" })).toBeAttached()
  await page.evaluate(() => window.scrollTo(0, 900))
  await expect.poll(() => page.evaluate(() => scrollY)).toBe(900)
  await tab(page, /^Alerts/).click()
  await expect(page).toHaveURL(`${at}/alerts`)
  await expect.poll(() => page.evaluate(() => scrollY)).toBe(0)
  await tab(page, /^Devices/).click()
  await expect(page).toHaveURL(`${at}/devices?search=meter`)
  await expect.poll(() => page.evaluate(() => scrollY)).toBe(900)

  // Further in, the same; then the tab's own tap goes to the list, and again to its top.
  await page.getByRole("link", { name: "Meter 20" }).click()
  await expect(page).toHaveURL(`${at}/devices/${device(20)}`)
  await tab(page, /^Home/).click()
  await tab(page, /^Devices/).click()
  await expect(page).toHaveURL(`${at}/devices/${device(20)}`)
  await tab(page, /^Devices/).click()
  await expect(page).toHaveURL(`${at}/devices`)
  await expect(page.getByRole("link", { name: "Meter 39" })).toBeAttached()
  await page.evaluate(() => window.scrollTo(0, 700))
  await tab(page, /^Devices/).click()
  await expect.poll(() => page.evaluate(() => scrollY)).toBe(0)
  await expect(page).toHaveURL(`${at}/devices`)
  expect(errors).toEqual([])
})

test("back leads to the screen before, and to the list after a tab or a link from outside", async ({ page }) => {
  await setup(page)
  const back = header(page).getByRole("link", { name: /^Back to/ })
  // From a link: nothing came before.
  await page.goto(`${at}/devices/${device(3)}`)
  await back.click()
  await expect(page).toHaveURL(`${at}/devices`)
  // From the list, and with the phone's own gesture.
  await page.getByRole("link", { name: "Meter 5", exact: true }).click()
  await expect(page).toHaveURL(`${at}/devices/${device(5)}`)
  const steps = await page.evaluate(() => history.length)
  await back.click()
  await expect(page).toHaveURL(`${at}/devices`)
  expect(await page.evaluate(() => history.length)).toBe(steps)
  await page.goForward()
  await expect(page).toHaveURL(`${at}/devices/${device(5)}`)
  // Left and returned to by its tab: back is out of the device, not to Home.
  await tab(page, /^Home/).click()
  await tab(page, /^Devices/).click()
  await expect(page).toHaveURL(`${at}/devices/${device(5)}`)
  await back.click()
  await expect(page).toHaveURL(`${at}/devices`)
  await page.goBack()
  await expect(page).toHaveURL(`${at}/devices/${device(5)}`)
})

const pages = ["Reports", "Automations", "Hierarchy", "Gateways", "Overrides", "Discovery"]
const computer = ["Device profiles", "Device adapters", "Integrations", "Connections", "Telemetry viewer", "Settings"]

test("the menu has everything that is not a tab, for a manager and for a viewer", async ({ page }) => {
  const { errors } = await setup(page)
  await page.goto(`${at}/home`)
  await header(page).getByRole("button", { name: "Acme Plant Operations, menu" }).click()
  const names = (group: string) => menu(page).getByRole("region", { name: group, exact: true }).getByRole("listitem").allInnerTexts()
  const first = async (group: string) => (await names(group)).map((text) => text.split("\n")[0])
  expect(await first("Pages")).toEqual(pages)
  expect(await first("Made for a computer")).toEqual(computer)
  expect(await first("Help")).toEqual(["Help", "Support"])
  expect(await first("Manager")).toEqual(["Appearance", "My notifications", "Security", "Billing accounts", "Install app", "Sign out"])
  await expect(menu(page).getByRole("link", { name: "Discovery 4 waiting" })).toBeVisible()
  await expectPhoneFit(page)

  // A page of the menu lights no tab, and the menu is there too.
  await menu(page).getByRole("link", { name: "Connections" }).click()
  await expect(menu(page)).toHaveCount(0)
  await expect(page).toHaveURL(`${at}/connections`)
  await expect(tabs(page).locator("[aria-current]")).toHaveCount(0)
  await header(page).getByRole("button", { name: "Menu", exact: true }).click()
  await expect(menu(page).getByRole("link", { name: "Connections" })).toHaveAttribute("aria-current", "page")
  // The phone's back gesture closes it with the page under it.
  await page.goBack()
  await expect(menu(page)).toHaveCount(0)
  expect(errors).toEqual([])

  const viewer = await page.context().newPage()
  await setup(viewer, { capabilities: { ...everything, devices: { ...everything.devices, manage: false }, device_profiles: { create: false, update: false } } })
  await viewer.goto(`${at}/alerts`)
  await header(viewer).getByRole("button", { name: "Menu", exact: true }).click()
  const seen = async (group: string) => (await menu(viewer).getByRole("region", { name: group, exact: true }).getByRole("listitem").allInnerTexts()).map((text) => text.split("\n")[0])
  expect(await seen("Pages")).toEqual(pages.filter((name) => name !== "Discovery"))
  expect(await seen("Made for a computer")).toEqual(["Connections", "Settings"])
})

test("search, Help and the assistant open from the menu and from More actions", async ({ page }) => {
  const { errors } = await setup(page)
  await page.goto(`${at}/devices/${device(3)}`)
  await header(page).getByRole("button", { name: "More actions" }).click()
  const more = page.getByRole("dialog", { name: "More actions" })
  await expect(more.getByRole("button").last()).toHaveText("Help")
  await expectPhoneFit(page)
  await more.getByRole("button", { name: "Ask the assistant" }).click()
  const panel = page.getByRole("dialog", { name: "Assistant", exact: true })
  await expect(panel).toBeVisible()
  await page.keyboard.press("Escape")
  await expect(panel).toHaveCount(0)
  await expect(page).toHaveURL(`${at}/devices/${device(3)}`)

  await tab(page, /^Alerts/).click()
  await header(page).getByRole("button", { name: "Menu", exact: true }).click()
  await menu(page).getByRole("button", { name: "Search or jump to" }).click()
  const search = page.getByRole("dialog", { name: "Search or jump to" })
  await expect(search.getByRole("combobox")).toBeFocused()
  await settled(page)
  expect(await search.boundingBox()).toEqual({ x: 0, y: 0, width: 390, height: 844 })
  await expectPhoneFit(page)
  await search.getByRole("button", { name: "Cancel" }).click()
  await expect(search).toHaveCount(0)

  await header(page).getByRole("button", { name: "Menu", exact: true }).click()
  await menu(page).getByRole("button", { name: "Help" }).click()
  await expect(panel).toBeVisible()
  await expect(menu(page)).toHaveCount(0)
  expect(errors).toEqual([])
})

test("switching organization in the menu keeps the section and forgets the tabs", async ({ page }) => {
  await setup(page, { organizations: 2 })
  await page.goto(`${at}/devices/${device(3)}`)
  await tab(page, /^Alerts/).click()
  await header(page).getByRole("button", { name: "Menu", exact: true }).click()
  await menu(page).getByRole("button", { name: "Organization: Acme Plant Operations" }).click()
  await page.getByRole("option", { name: "Northstar" }).click()
  await expect(page).toHaveURL(`/organizations/${other}/alerts`)
  await expect(menu(page)).toHaveCount(0)
  await tab(page, /^Devices/).click()
  await expect(page).toHaveURL(`/organizations/${other}/devices`)
})

test("a tab shows only for what the person may open, and one alone is no bar", async ({ page }) => {
  await setup(page, { assistant: false, capabilities: { ...everything, dashboards: { view: false } } })
  await page.goto(`${at}/home`)
  await expect(tabs(page).getByRole("link")).toHaveText([/Home/, /Alerts/, /Devices/])
  await header(page).getByRole("button", { name: "More actions" }).click()
  await expect(page.getByRole("dialog", { name: "More actions" }).getByRole("button")).toHaveText(["Help"])
  await page.keyboard.press("Escape")
  // Earlier conversations can still be read.
  await header(page).getByRole("button", { name: /, menu$/ }).click()
  await expect(menu(page).getByRole("link", { name: "Assistant" })).toBeVisible()

  const alone = await page.context().newPage()
  await setup(alone, { capabilities: { devices: { view: false, manage: false }, dashboards: { view: false }, reports: {}, entities: { view: false } } })
  await alone.goto(`${at}/automation`)
  await expect(header(alone).getByRole("heading", { name: "Automations" })).toBeVisible()
  await expect(tabs(alone)).toHaveCount(0)
  await header(alone).getByRole("button", { name: "Menu", exact: true }).click()
  await expect(menu(alone).getByRole("link", { name: "Assistant" })).toBeVisible()
})

test("the bar makes way for a page's own bar and for the keyboard, and asks about unsaved changes", async ({ page }) => {
  await setup(page)
  await page.goto(`${at}/support/new`)
  await expect(page.locator("[data-sticky-bar]").first()).toBeInViewport()
  await expect(tabs(page)).toBeHidden()

  await page.goto(`${at}/devices`)
  await expect(tabs(page)).toBeVisible()
  // What a phone does when its keyboard opens: the visible part gets shorter, the window does not.
  const keyboard = (height: number) =>
    page.evaluate((height) => {
      Object.defineProperty(window.visualViewport!, "height", { configurable: true, get: () => height })
      window.visualViewport!.dispatchEvent(new Event("resize"))
    }, height)
  await keyboard(500)
  await expect(tabs(page)).toBeVisible()
  await page.getByRole("searchbox").or(page.getByRole("textbox")).first().focus()
  await expect(tabs(page)).toBeHidden()
  await keyboard(844)
  await expect(tabs(page)).toBeVisible()
})

test("leaving a form with unsaved changes by a tab asks first", async ({ page }) => {
  await setup(page)
  await page.goto(`${at}/automation/new`)
  const name = page.getByRole("textbox").first()
  await name.fill("Cold store")
  await tab(page, /^Devices/).click()
  const asked = page.getByRole("alertdialog", { name: "Leave without saving?" })
  await expect(asked).toBeVisible()
  await asked.getByRole("button", { name: "Keep editing" }).click()
  await expect(page).toHaveURL(`${at}/automation/new`)
  await tab(page, /^Devices/).click()
  await asked.getByRole("button", { name: "Discard and leave" }).click()
  await expect(page).toHaveURL(`${at}/devices`)
})

test("before an organization is open there is a menu and no tab bar", async ({ page }) => {
  await setup(page, { organizations: 2 })
  await page.goto("/account/security")
  await expect(header(page)).toBeVisible()
  await expect(tabs(page)).toHaveCount(0)
  await header(page).getByRole("button", { name: "Menu", exact: true }).click()
  await expect(menu(page).getByRole("button", { name: "Choose organization" })).toBeVisible()
  await expect(menu(page).getByRole("button", { name: "Sign out" })).toBeVisible()
  await expectPhoneFit(page)
})

test("from 768 px the side menu is as it was", async ({ page }) => {
  await setup(page)
  await page.setViewportSize({ width: 768, height: 1024 })
  await page.goto(`${at}/devices`)
  await expect(page.getByRole("navigation", { name: "Workspace" }).getByRole("link", { name: "Devices" })).toBeVisible()
  await expect(tabs(page)).toHaveCount(0)
  await expect(header(page).getByRole("button", { name: "Menu", exact: true })).toHaveCount(0)
})

for (const theme of ["dark", "light"] as const)
  test(`the shell has no accessibility problems in ${theme}`, async ({ page }) => {
    await page.addInitScript((theme) => localStorage.setItem("theme", theme), theme)
    await setup(page, { waiting: 3, organizations: 2 })
    const check = async () => {
      await settled(page)
      expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])
    }
    await page.goto(`${at}/home`)
    await expect(tab(page, "Alerts, 3 waiting for you")).toBeVisible()
    await expect(header(page).getByRole("heading", { name: "Home, Acme Plant Operations, menu" })).toBeVisible()
    await check()
    await page.goto(`${at}/devices/${device(3)}`)
    await expect(header(page).getByRole("heading", { name: "Meter 3" })).toBeVisible()
    await check()
    await page.goto(`${at}/reports`)
    await header(page).getByRole("button", { name: "Menu", exact: true }).click()
    await expect(menu(page)).toBeVisible()
    await check()
  })
