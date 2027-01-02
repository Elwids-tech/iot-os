import { test, expect, type Page } from "@playwright/test"
import { expectPhoneFit } from "./support/phone-fit"
import { accessible, ago, device, id, org, plant, quiet, setup, trigger, warm, type Item } from "./support/alerts-mock"

/*
 * Home on a phone (spec 056, US2): what needs this person, the first of it in full with one
 * tap to acknowledge (SC-001), and then all that Home has on a computer (FR-011).
 */

const home = `/organizations/${org}/home`
const first = (page: Page) => page.getByRole("article")
const others = (page: Page) => page.getByRole("list", { name: "Also waiting for you" }).getByRole("listitem")
const headline = (page: Page, name: string) => page.getByRole("heading", { level: 2, name, exact: true })
const board = (number: number, extra: Record<string, unknown>) => ({ uuid: `f${number}`, name: `Dashboard ${number}`, starred: false, last_viewed_at: null, widgets: [], ...extra })
const counts = (devices: Record<string, number>) => ({ devices: { active: 0, online: 0, offline: 0, unknown: 0, registered: 0, deactivated: 0, silent: 0, ...devices } })

test.use({ viewport: { width: 390, height: 844 }, hasTouch: true })

test("says how many need me and shows the first with its value, limit and chart", async ({ page }) => {
  const state = await setup(page)
  await page.goto(home)
  await expect(headline(page, "Two things need you")).toBeVisible()
  await expect(page.getByText("312 of 318 devices are online.")).toBeVisible()
  const card = first(page)
  await expect(card).toHaveAccessibleName("Too warm — Cold room 2")
  await expect(card).toContainText(/Critical.*Cold store · 11 min/)
  await expect(card).toContainText("8.4 °C")
  await expect(card).toContainText("limit 5.0 °C")
  // The newest reading, not the one that raised it (FR-010).
  await expect(card).toContainText(/Latest Temperature, \d+ s ago/)
  await expect(card.getByRole("img", { name: /Temperature: °C around this alert, with its limit of 5/ })).toBeVisible()
  await expect(others(page)).toHaveCount(1)
  await expect(others(page)).toContainText("Loading dock sensor")
  await expect(page.getByRole("link", { name: "All alerts" })).toBeVisible()
  await expect(page.getByText("4 active in the organization")).toBeVisible()
  // The button is on the first screen, above the tab bar.
  const box = (await card.getByRole("button", { name: "Acknowledge" }).boundingBox())!
  expect(box.y + box.height).toBeLessThan(844 - 60)
  await expectPhoneFit(page)
  await accessible(page)
  await card.getByRole("link").click()
  await expect(page).toHaveURL(new RegExp(`/alerts/${id(1)}$`))
  expect(state.errors).toEqual([])
})

test("one tap acknowledges the first alert, which goes only once the platform said so", async ({ page }) => {
  const state = await setup(page)
  let answer = () => {}
  state.hold = new Promise((resolve) => (answer = resolve))
  await page.goto(home)
  await first(page).getByRole("button", { name: "Acknowledge" }).click()
  await expect(first(page).getByRole("button", { name: "Acknowledging…" })).toBeVisible()
  // A second tap sends nothing more.
  await first(page).getByRole("button", { name: "Acknowledging…" }).click({ force: true })
  await page.waitForTimeout(300)
  await expect(headline(page, "Two things need you")).toBeVisible()
  await expect(first(page)).toHaveAccessibleName("Too warm — Cold room 2")
  answer()
  await expect(headline(page, "One thing needs you")).toBeVisible()
  await expect(first(page)).toHaveAccessibleName("Device offline — Loading dock sensor")
  await expect(page.getByText("Acknowledged Too warm — Cold room 2.")).toBeVisible()
  await expect(page.getByRole("link", { name: /^Alerts.*1/ })).toBeVisible()
  // The button is gone; the headline has the focus and says what is left.
  await expect(headline(page, "One thing needs you")).toBeFocused()
  expect(state.acknowledgements).toEqual([{ alert_uuids: [id(1)] }])
  await first(page).getByRole("button", { name: "Acknowledge" }).click()
  await expect(headline(page, "Nothing waits for you")).toBeVisible()
  await expect(first(page)).toHaveCount(0)
  expect(state.errors).toEqual([])
})

test("a refusal stays on the alert", async ({ page }) => {
  const state = await setup(page)
  state.refuse = 403
  await page.goto(home)
  await first(page).getByRole("button", { name: "Acknowledge" }).click()
  await expect(first(page).getByRole("alert")).toContainText("Not acknowledged. You do not have permission")
  await expect(first(page).getByRole("button", { name: "Acknowledge" })).toBeVisible()
  await expect(headline(page, "Two things need you")).toBeVisible()
})

test("shows five at most, the most severe first and then the newest", async ({ page }) => {
  const alerts = [
    quiet(1, "device_offline", "Old warning", { mine: true, activated_at: ago(300) }),
    ...Array.from({ length: 10 }, (_, index) => quiet(10 + index, "device_offline", `Sensor ${index + 1}`, { mine: true, activated_at: ago(20 + index) })),
    warm(3, "Cold room 3", { mine: true, activated_at: ago(600) }),
  ]
  await setup(page, { alerts })
  await page.goto(home)
  await expect(headline(page, "12 things need you")).toBeVisible()
  await expect(first(page)).toHaveAccessibleName("Too warm — Cold room 3")
  await expect(others(page)).toHaveCount(4)
  await expect(others(page).first()).toContainText("Sensor 1")
  await expect(page.getByText("7 more for you · 12 active in the organization")).toBeVisible()
  await page.getByRole("link", { name: "All alerts" }).click()
  await expect(page.getByRole("radio", { name: /^For you/ })).toBeChecked()
})

test("says when nothing waits for me and how many the organization has", async ({ page }) => {
  await setup(page, { alerts: plant().map((alert) => ({ ...alert, mine: false })) })
  await page.goto(home)
  await expect(headline(page, "Nothing waits for you")).toBeVisible()
  await expect(first(page)).toHaveCount(0)
  await expect(page.getByText("3 not acknowledged")).toBeVisible()
  await expectPhoneFit(page)
  await accessible(page)
  await page.getByRole("link", { name: "4 active alerts in the organization" }).click()
  await expect(page.getByRole("radio", { name: /^All active/ })).toBeChecked()
})

test("with no alerts at all it says so, without empty boxes", async ({ page }) => {
  await setup(page, { alerts: [], overview: counts({ active: 318, online: 318 }), dashboards: [board(1, { starred: true })] })
  await page.goto(home)
  await expect(headline(page, "All quiet")).toBeVisible()
  await expect(page.getByText("All 318 devices are online.")).toBeVisible()
  for (const list of ["Also waiting for you", "All alerts", "Also worth a look", "Recent commands"]) await expect(page.getByRole("list", { name: list })).toHaveCount(0)
  await expectPhoneFit(page)
  await accessible(page)
})

test("a new organization is told where to start", async ({ page }) => {
  const overview = { ...counts({}), automations: {}, discovery: { pending: 4 } }
  await setup(page, { alerts: [], overview, dashboards: [] })
  await page.goto(home)
  await expect(headline(page, "Welcome to Acme Plant Operations")).toBeVisible()
  await expect(page.getByText("Nothing is connected yet.")).toBeVisible()
  const start = page.getByRole("list", { name: "Get started" })
  await expect(start.getByRole("link", { name: "Add a device" })).toHaveAttribute("href", `/organizations/${org}/devices/onboard`)
  await expect(start.getByRole("link", { name: "4 data sources are waiting" })).toBeVisible()
  await expectPhoneFit(page)
  await accessible(page)
})

test("an offline alert says in words what happened", async ({ page }) => {
  const gateway = plant().find((alert) => alert.kind === "gateway_offline")!
  await setup(page, { alerts: [{ ...gateway, mine: true }] as Item[] })
  await page.goto(home)
  await expect(headline(page, "One thing needs you")).toBeVisible()
  await expect(first(page)).toContainText(/Nothing heard since .*\. 14 devices went quiet with it\./)
  await expect(first(page).getByRole("img", { name: /around this alert/ })).toHaveCount(0)
  await expectPhoneFit(page)
  await accessible(page)
})

test("an automation without one limit says its sentence and draws nothing", async ({ page }) => {
  const two = { ...trigger, readings: [...trigger.readings, { ...trigger.readings[0], name: "Humidity" }], condition: null }
  await setup(page, { alerts: [warm(1, "Cold room 2", { mine: true, trigger: two })] })
  await page.goto(home)
  await expect(first(page)).toContainText("This automation watches Temperature and Humidity.")
  await expect(first(page).getByRole("img", { name: /around this alert/ })).toHaveCount(0)
  await expect(first(page)).not.toContainText("8.4")
})

test("somebody who may not acknowledge has no button for it", async ({ page }) => {
  const state = await setup(page, { manage: false, assistant: false })
  await page.goto(home)
  await expect(headline(page, "Two things need you")).toBeVisible()
  await expect(first(page)).toContainText("8.4 °C")
  await expect(page.getByRole("button", { name: /^Acknowledg|^Ask why/ })).toHaveCount(0)
  await expectPhoneFit(page)
  expect(state.errors).toEqual([])
})

test("somebody the alert told may acknowledge it without managing devices", async ({ page }) => {
  await setup(page, { manage: false, alerts: [warm(1, "Cold room 2", { mine: true, may_acknowledge: true })] })
  await page.goto(home)
  await first(page).getByRole("button", { name: "Acknowledge" }).click()
  await expect(headline(page, "Nothing waits for you")).toBeVisible()
})

test("Ask why writes a question that names the alert, and does not send it", async ({ page }) => {
  const asked: string[] = []
  page.on("request", (request) => request.method() === "POST" && request.url().includes("/assistant") && asked.push(request.url()))
  await setup(page)
  await page.goto(home)
  await first(page).getByRole("button", { name: "Ask why" }).click()
  const box = page.getByRole("textbox", { name: /message|ask/i })
  await expect(box).toHaveValue("Why was @Too warm — Cold room 2 raised, and what should I check first?")
  expect(asked.filter((url) => /messages|runs/.test(url))).toEqual([])
})

test("a part that fails says so, and the rest stays", async ({ page }) => {
  const state = await setup(page)
  state.failing = ["/alerts"]
  await page.goto(home)
  await expect(page.getByText("Could not load your alerts")).toBeVisible({ timeout: 15_000 })
  // Nobody knows what waits, so nothing says that nothing does.
  await expect(page.getByText(/Nothing waits|All quiet|No active alerts/)).toHaveCount(0)
  await expect(page.getByRole("region", { name: "Running" })).toContainText("318")
  state.failing = []
  await page.getByRole("button", { name: "Try again" }).click()
  await expect(headline(page, "Two things need you")).toBeVisible()

  state.failing = ["/overview", "/dashboards", `/alerts/${id(1)}`]
  await page.reload()
  await expect(headline(page, "Two things need you")).toBeVisible()
  await expect(page.getByText("Could not load dashboards")).toBeVisible({ timeout: 15_000 })
  await expect(page.getByText("Could not load the organization's figures")).toBeVisible({ timeout: 15_000 })
  await expect(first(page)).toContainText("What raised it could not be loaded.", { timeout: 15_000 })
  await expect(first(page).getByRole("button", { name: "Acknowledge" })).toBeVisible()
  await expectPhoneFit(page)
  expect(state.errors).toEqual([])
})

test("keeps all that Home has on a computer, below the alerts", async ({ page }) => {
  const overview = {
    devices: { active: 318, online: 300, offline: 14, unknown: 4, registered: 2, deactivated: 0, silent: 3 },
    automations: { applied: 11, failed: 1, suspended: 1, inactive: 5 }, discovery: { pending: 4 },
    commands: { uncertain: 1, recent: [{ uuid: "c1", device_name: "Compressor 3", status: "succeeded", created_at: ago(5) }] },
  }
  const dashboards = [board(1, {}), board(2, { last_viewed_at: ago(60) }), board(3, { starred: true }), board(4, { last_viewed_at: ago(10) }), board(5, {})]
  await setup(page, { overview, dashboards })
  await page.goto(home)
  const look = page.getByRole("list", { name: "Also worth a look" })
  for (const text of ["3 active devices have sent nothing for over a day", "1 command has an uncertain outcome", "2 automations failed or were suspended", "2 devices are registered but not set up"])
    await expect(look.getByRole("link", { name: text })).toBeVisible()
  const tiles = page.getByRole("region", { name: "Dashboards" }).getByRole("listitem")
  await expect(tiles).toHaveText([/Dashboard 3.*Starred/, /Dashboard 4.*Opened 10 min ago/, /Dashboard 2.*Opened 1 h ago/, /Dashboard 1.*Not opened yet/])
  const running = page.getByRole("region", { name: "Running" })
  await expect(running.getByRole("link")).toHaveText([/Devices318.*14 offline, 4 unknown/, /Automations11.*2 need a look, 5 off/, /New sources4.*Not added yet/])
  await expect(page.getByRole("list", { name: "Recent commands" })).toContainText("Compressor 3")
  await expectPhoneFit(page)
  await accessible(page)
})

for (const [name, size, text] of [["320 px", { width: 320, height: 640 }, 100], ["360 px", { width: 360, height: 740 }, 100], ["text at 200%", { width: 390, height: 844 }, 200]] as const)
  test(`fits at ${name}`, async ({ page }) => {
    await page.setViewportSize(size)
    await setup(page, { overview: { discovery: { pending: 4 }, commands: { uncertain: 1, recent: [{ uuid: "c1", device_name: "Compressor 3", status: "succeeded", created_at: ago(5) }] } }, dashboards: [board(1, { name: "Refrigeration and compressors", starred: true }), board(2, {})] })
    await page.goto(home)
    await page.addStyleTag({ content: `html { font-size: ${text}% }` })
    await expect(first(page)).toContainText("8.4 °C")
    await expect(others(page)).toHaveCount(1)
    await expectPhoneFit(page)
    // No word of the strip is cut.
    const cut = await page.getByRole("region", { name: "Running" }).getByRole("link").evaluateAll((links) => links.filter((link) => link.scrollWidth > link.clientWidth).map((link) => link.textContent))
    expect(cut).toEqual([])
  })

test("from 768 px Home is as it was", async ({ page }) => {
  await page.setViewportSize({ width: 768, height: 1000 })
  await setup(page, { alerts: [quiet(1, "device_offline", "Sensor", { mine: true, device_uuid: device(1) })] })
  await page.goto(home)
  await expect(page.getByRole("heading", { level: 1, name: "Home" })).toBeVisible()
  await expect(page.getByRole("heading", { name: "Needs attention" })).toBeVisible()
  await expect(first(page)).toHaveCount(0)
})
