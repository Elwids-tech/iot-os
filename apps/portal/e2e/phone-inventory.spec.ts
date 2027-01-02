import { test, expect, type Page } from "@playwright/test"
import { mockAssistant, mockRun } from "./assistant-mock"
import { base as alertsPath, id, org, plant, warm } from "./support/alerts-mock"
import { dashboardsPath, kindsPath, setupDashboards } from "./support/dashboards-mock"
import { devicePath } from "./support/device-mock"
import { devicesPath, everyState, setupDevices } from "./support/devices-mock"

/*
 * Nothing the phone had before spec 056 was lost (SC-005). One test for each "Today, then" table of
 * specs/056-phone-app/contracts/screens.md, and one step for each of its rows: that the part is there
 * and where the table says. What each part does is tested with its own screen.
 */

const at = `/organizations/${org}`
const tabs = (page: Page) => page.getByRole("navigation", { name: "Main", exact: true })
const header = (page: Page) => page.locator('[data-slot="page-header"]')
const sheet = (page: Page, name: string | RegExp) => page.getByRole("dialog", { name })
const close = async (page: Page) => {
  await page.keyboard.press("Escape")
  await expect(page.getByRole("dialog")).toHaveCount(0)
}
const menu = async (page: Page) => {
  await header(page).getByRole("button", { name: /(^M|, m)enu$/ }).click()
  return sheet(page, "Menu")
}
const more = async (page: Page) => {
  await header(page).getByRole("button", { name: "More actions" }).click()
  return sheet(page, "More actions")
}
const everything = {
  entities: { view: true, manage: true }, reports: { view: true, create: true }, device_profiles: { create: true, update: true }, features: { device_adapters: true },
}
/** Every page the side menu had that is not a tab. */
const destinations = ["Reports", "Automations", "Hierarchy", "Gateways", "Overrides", "Discovery", "Device profiles", "Device adapters", "Integrations", "Connections", "Telemetry viewer", "Settings", "Support"]

test.use({ viewport: { width: 390, height: 844 }, hasTouch: true })

test("the shell: the side menu, the top bar and the account", async ({ page }) => {
  const state = await setupDashboards(page, { alerts: plant(), capabilities: everything })
  Object.assign(state.person, { capabilities: { platform_administration: false, billing_accounts: true }, impersonation: { impersonator: { id: 9, name: "Ada", email: "ada@example.test" }, started_at: "2027-01-01T00:00:00Z" } })
  await page.goto(`${at}/home`)
  await test.step("the entries and their counts are the tab bar and the menu", async () => {
    await expect(tabs(page).getByRole("link")).toHaveText([/Home/, /Alerts/, /Devices/, /Dashboards/, /Assistant/])
    await expect(tabs(page).getByRole("link", { name: /^Alerts, \d+ waiting for you$/ })).toBeVisible()
    const open = await menu(page)
    for (const name of destinations) await expect(open.getByRole("link", { name: new RegExp(`^${name}`) })).toBeVisible()
  })
  await test.step("the organization and search are in the menu", async () => {
    await expect(sheet(page, "Menu")).toContainText("Acme Plant Operations")
    await expect(sheet(page, "Menu").getByRole("button", { name: "Search or jump to" })).toBeVisible()
  })
  await test.step("the account is in the menu, with Help", async () => {
    for (const name of ["Help", "Appearance", "Leave impersonation", "Sign out"]) await expect(sheet(page, "Menu").getByRole("button", { name })).toBeVisible()
    for (const name of ["My notifications", "Security", "Billing accounts"]) await expect(sheet(page, "Menu").getByRole("link", { name })).toBeVisible()
  })
  await close(page)
  await test.step("search is on Home too, and Help and the assistant in More on every screen", async () => {
    await expect(header(page).getByRole("button", { name: "Search or jump to" })).toBeVisible()
    for (const path of [`${at}/home`, alertsPath, devicePath, kindsPath, `${at}/connections`]) {
      await page.goto(path)
      const open = await more(page)
      for (const name of ["Ask the assistant", "Help"]) await expect(open.getByRole("button", { name })).toBeVisible()
      await close(page)
    }
  })
  await test.step("somebody else's account is said over the content", async () => {
    await page.goto(`${at}/home`)
    await expect(page.getByRole("button", { name: "Leave impersonation" })).toBeInViewport({ ratio: 1 })
  })
  expect(state.errors).toEqual([])
})

test("any tab is one tap from any screen, and every other page two (SC-004)", async ({ page }) => {
  const state = await setupDashboards(page, { alerts: plant(), capabilities: everything })
  for (const path of [`${at}/home`, alertsPath, `${alertsPath}/events`, `${alertsPath}/told`, devicesPath, devicePath, `${devicePath}/data`, `${devicePath}/commands`, dashboardsPath, kindsPath, `${at}/assistant`, `${at}/connections`])
    await test.step(path.replace(at, ""), async () => {
      await page.goto(path)
      await expect(header(page).getByRole("heading", { level: 1 })).toBeVisible()
      await expect(tabs(page).getByRole("link")).toHaveCount(5)
      for (const tab of await tabs(page).getByRole("link").all()) await expect(tab).toBeInViewport({ ratio: 1 })
    })
  await page.goto(`${at}/home`)
  for (const name of destinations) {
    const link = (await menu(page)).getByRole("link", { name: new RegExp(`^${name}`) })
    const path = (await link.getAttribute("href"))!
    await link.click()
    await expect(page).toHaveURL(new RegExp(path.split("?")[0]))
    await expect(header(page).getByRole("heading", { level: 1 })).toBeVisible()
  }
  expect(state.errors).toEqual([])
})

test("Alerts: conditions, filters, sorting, selecting, the event log and the bell", async ({ page }) => {
  const state = await setupDashboards(page, { alerts: plant(), capabilities: everything })
  const mute = { uuid: "m1", target: { type: "device", uuid: id(3), name: "Compressor 3" }, reason: "Maintenance", from: new Date(Date.now() - 60_000).toISOString(), until: new Date(Date.now() + 3_600_000).toISOString(), created_by: { id: 1, name: "Sam" }, ended_at: null }
  await page.route(`**/api/v1/organizations/${org}/connectivity/mutes*`, (route) => route.fulfill({ json: { data: [mute] } }))
  await page.goto(alertsPath)
  await test.step("the conditions are views, and both together a filter", async () => {
    await expect(page.getByRole("radiogroup", { name: "Alerts to show" }).getByRole("radio")).toHaveText([/^For you\s*\d/, /^All active\s*\d/, /^Cleared/])
    await page.getByRole("button", { name: "Filters", exact: true }).click()
    await expect(sheet(page, "Filter alerts").getByRole("radio", { name: "Both" })).toBeVisible()
  })
  await test.step("every filter is in the sheet", async () => {
    const filters = sheet(page, "Filter alerts")
    for (const name of ["Acknowledgement", "Kind", "Device", "Place, and below", "Workflow", "Repeats"]) await expect(filters.getByText(name, { exact: true }).first()).toBeVisible()
    await expect(filters.getByRole("checkbox", { name: "Opened while muted" })).toBeVisible()
    await close(page)
  })
  await test.step("the active mutes are a line that opens them", async () => {
    await page.getByRole("button", { name: "1 mute of offline alerts" }).click()
    await expect(page.getByRole("list", { name: "Active mutes" })).toContainText("Compressor 3")
  })
  await test.step("search is in the header", () => expect(header(page).getByRole("button", { name: "Search alerts" })).toBeVisible())
  await test.step("sorting, selecting, the event log, the bell's list and the settings are in More", async () => {
    const open = await more(page)
    for (const name of [/^Show oldest first/, /^Select/]) await expect(open.getByRole("button", { name })).toBeVisible()
    for (const name of ["Event log", "What I was told", "Notification settings"]) await expect(open.getByRole("link", { name })).toBeVisible()
  })
  await test.step("the bell's list has mark all read, sound and my notifications", async () => {
    await sheet(page, "More actions").getByRole("link", { name: "What I was told" }).click()
    await expect(page.getByRole("button", { name: "Mark all read" })).toBeVisible()
    await expect(page.getByRole("switch", { name: /^Sound for new alerts/ })).toBeVisible()
    await expect(page.getByRole("link", { name: "My notifications" })).toBeVisible()
  })
  await test.step("several are acknowledged from the bar", async () => {
    await page.goto(alertsPath)
    await (await more(page)).getByRole("button", { name: /^Select/ }).click()
    await page.getByRole("checkbox").first().click()
    await expect(page.getByRole("button", { name: /^Acknowledge/ }).last()).toBeInViewport({ ratio: 1 })
  })
  expect(state.errors).toEqual([])
})

test("one alert: every part it had", async ({ page }) => {
  const state = await setupDashboards(page, { alerts: plant().map((alert, index) => ({ ...alert, muted: index === 1 })), capabilities: everything })
  const detail = page.getByRole("region", { name: "Alert detail" })
  await page.goto(`${alertsPath}/${id(1)}`)
  await expect(detail.getByRole("combobox", { name: "Assignee" })).toBeVisible()
  await expect(detail.getByLabel("Add a comment")).toBeVisible()
  await expect(detail.getByRole("button", { name: "Retry push" })).toBeVisible()
  await expect(detail.getByRole("button", { name: /^Raised 2 times/ })).toBeVisible()
  await expect(detail.getByRole("link", { name: "Cold room 2", exact: true })).toBeVisible()
  await expect(detail.getByRole("link", { name: "Cold chain" })).toBeVisible()
  await expect(page.getByRole("button", { name: "Acknowledge alert" })).toBeInViewport({ ratio: 1 })
  // An offline one has its figures, and a gateway's the devices behind it.
  await page.goto(`${alertsPath}/${id(2)}`)
  await expect(detail.getByText("Opened while muted")).toBeVisible()
  await detail.getByRole("button", { name: "Offline details" }).click()
  await expect(detail.getByText("Offline after", { exact: true })).toBeVisible()
  await page.goto(`${alertsPath}/${id(3)}`)
  await expect(detail.getByRole("button", { name: "Show all 14" })).toBeVisible()
  expect(state.errors).toEqual([])
})

test("Devices: views, filters, sorting, selecting and what waits", async ({ page }) => {
  const [first, ...rest] = everyState()
  const state = await setupDevices(page, { devices: [first, ...rest, { row: { ...first.row, uuid: id(77), name: "Old sensor", lifecycle: "archived" } }], waiting: 3, capabilities: everything })
  await page.goto(devicesPath)
  await expect(page.getByRole("radiogroup", { name: "Status" }).getByRole("radio")).toHaveText([/^All/, /^Online/, /^Offline/, /^Needs setup/])
  await expect(page.getByRole("searchbox", { name: "Search devices" })).toBeVisible()
  await expect(page.getByRole("link", { name: "3 new data sources are waiting" })).toBeVisible()
  await expect(page.getByText("1 archived device hidden")).toBeVisible()
  await expect(header(page).getByRole("link", { name: "Add device" })).toBeVisible()
  await header(page).getByRole("button", { name: "Filters", exact: true }).click()
  const filters = sheet(page, "Filter devices")
  for (const name of ["Other statuses", "Lifecycle", "Profile"]) await expect(filters.getByRole("combobox", { name })).toBeVisible()
  await expect(filters.getByText("Place, and below")).toBeVisible()
  await close(page)
  const open = await more(page)
  await expect(open.getByRole("button", { name: /^Sort: / })).toBeVisible()
  await open.getByRole("button", { name: "Select", exact: true }).click()
  await page.getByRole("checkbox", { name: "Select Cold room 2" }).click()
  await page.getByRole("button", { name: "Actions for 1 device" }).click()
  for (const name of ["Export CSV", "Move in the hierarchy…", "Take out of the hierarchy…"]) await expect(page.getByRole("menuitem", { name })).toBeVisible()
  expect(state.errors).toEqual([])
})

test("one device: readings, controls, commands and every action", async ({ page }) => {
  const state = await setupDashboards(page, { alerts: [warm(1, "Cold room 2", { mine: true })], capabilities: everything })
  await page.goto(devicePath)
  await test.step("a reading opens its chart, its thresholds and Add to dashboard", async () => {
    await page.getByRole("list", { name: "Other readings" }).getByRole("button", { name: /Humidity/ }).click()
    const reading = sheet(page, "Humidity")
    await expect(reading.getByRole("img", { name: / over time$/ })).toBeVisible()
    for (const name of ["Set thresholds", "Add to dashboard"]) await expect(reading.getByRole("button", { name })).toBeVisible()
    await close(page)
  })
  await test.step("the trend range, the controls, and commands with their history", async () => {
    await expect(page.getByRole("combobox", { name: "Trend range" })).toBeVisible()
    await expect(page.locator("#device-controls").getByRole("switch")).toBeVisible()
    await expect(page.locator("#device-controls").getByRole("link", { name: "Commands and history" })).toBeVisible()
  })
  await test.step("what a row of the list said, and its menu", async () => {
    for (const text of ["Code", "Profile"]) await expect(page.getByText(text, { exact: true }).first()).toBeVisible()
    const open = await more(page)
    for (const name of ["Add to dashboard", "Edit details", "Mute offline alerts…", /^Archive device/]) await expect(open.getByRole("button", { name })).toBeVisible()
    await close(page)
  })
  await test.step("every tab opens", async () => {
    for (const name of ["Data", "Configuration", "Connectivity", "Overview"]) {
      await page.getByRole("tab", { name }).click()
      await expect(page.getByRole("heading", { level: 1, name: "Cold room 2" })).toBeVisible()
    }
  })
  expect(state.errors).toEqual([])
})

test("dashboards and the assistant: the library, a dashboard's controls and conversations", async ({ page }) => {
  const state = await setupDashboards(page, { capabilities: everything })
  await mockAssistant(page, { conversations: [{ id: "c1", title: "Why is cold room 2 warm?", runs: [mockRun("r1", "Why is cold room 2 warm?", "The door has been open since 14:09.")] }] })
  await page.goto(dashboardsPath)
  await test.step("the library has views, search, filters, new and import", async () => {
    await expect(page.getByRole("radiogroup", { name: "View" }).getByRole("radio")).toHaveCount(4)
    for (const name of ["Search dashboards", "Filters"]) await expect(header(page).getByRole("button", { name, exact: true })).toBeVisible()
    const open = await more(page)
    for (const name of ["New dashboard", "From template…", "From device profile…", "Import JSON…", "Select", /^Sort: /]) await expect(open.getByRole("button", { name })).toBeVisible()
    await close(page)
  })
  await page.goto(kindsPath)
  await test.step("a dashboard has its switcher, star, time and the rest", async () => {
    await expect(page.getByRole("button", { name: "Star dashboard" })).toBeVisible()
    const open = await more(page)
    for (const name of ["Share", "Copy link", "Kiosk", "Export JSON"]) await expect(open.getByRole("button", { name })).toBeVisible()
    await expect(open.getByText("Editing needs a larger screen")).toBeVisible()
    await close(page)
    await page.getByRole("button", { name: /^Time range/ }).click()
    const time = sheet(page, "Time range")
    for (const name of ["Previous interval", "Next interval", "Zoom out", "Compare previous period", "Refresh dashboard"]) await expect(time.getByRole("button", { name })).toBeVisible()
    await expect(time.getByRole("combobox", { name: "Auto refresh" })).toBeVisible()
    await close(page)
    await page.getByRole("button", { name: "Cold chain" }).click()
    await expect(page.getByRole("option", { name: /Energy by line/ })).toBeVisible()
  })
  await page.goto(`${at}/assistant/c1`)
  await test.step("the assistant has its conversations, a new one, its menu, files and @", async () => {
    for (const name of ["All conversations", "New conversation"]) await expect(header(page).getByRole("button", { name })).toBeVisible()
    for (const name of ["Attach files", "Name a device, an automation or anything else"]) await expect(page.getByRole("button", { name }).first()).toBeVisible()
    const open = await more(page)
    for (const name of ["Rename conversation", "Delete conversation"]) await expect(open.getByRole("button", { name })).toBeVisible()
  })
  expect(state.errors).toEqual([])
})
