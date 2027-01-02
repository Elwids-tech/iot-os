import { test, expect, type Page } from "@playwright/test"
import { accessible, ago, device, org, warm } from "./support/alerts-mock"
import { devicePath, meter, setupDevice } from "./support/device-mock"
import { expectPhoneFit } from "./support/phone-fit"

/* One device on a phone (spec 056, US4 and US5): what it reads first, then what can be set. */

const tiles = (page: Page) => page.getByRole("list", { name: "Other readings" }).getByRole("listitem")
const main = (page: Page) => page.locator('[aria-label="Main reading"]')
const controls = (page: Page) => page.locator("#device-controls")
const sheet = (page: Page, name: string) => page.getByRole("dialog", { name, exact: true })
const top = async (page: Page, name: string) => (await page.getByRole("heading", { name, exact: true }).first().boundingBox())!.y
const offline = { presence: "offline", last_seen_at: ago(42), offline_alert: { uuid: "a2", kind: "device_offline", cause: "missed_check_in", since: ago(42), subject: null } }
const hot = { parameter_uuid: "9e000000-0000-4000-8000-000000000001", parameter_key: "temperature", parameter_label: "Temperature", set_uuid: "s1", source: "profile", kind: "numeric", unit: "°C", unit_changed: false, definition: { ranges: [{ key: "ok", from: null, label: "Normal", level: "normal", alert: false }, { key: "hot", from: 8, label: "Hot", level: "critical", alert: false }] } }

test.use({ viewport: { width: 390, height: 844 }, hasTouch: true })

test("the alert, the main reading, the others and the controls come in this order", async ({ page }) => {
  const state = await setupDevice(page, {
    alerts: [warm(7, "Cold room 2", { device_uuid: device(1), workflow_name: "Too humid", severity: "warning" }), warm(1, "Cold room 2", { mine: true })],
    controls: ["power", "setpoint"],
  })
  state.thresholds = [hot]
  await page.goto(devicePath)
  // Name, state and place, once each.
  await expect(page.getByRole("heading", { level: 1, name: "Cold room 2" })).toBeVisible()
  await expect(page.locator('[data-slot="entity-status"]')).toHaveText("OnlineCold store")
  // The worst alert, whatever order they came in.
  const alert = page.getByRole("list", { name: "Open alert" }).getByRole("listitem")
  await expect(alert).toHaveCount(1)
  await expect(alert).toContainText("Too warm")
  await expect(page.getByRole("link", { name: "1 more open alert" })).toHaveAttribute("href", `/organizations/${org}/alerts?condition=active&device=${meter}`)
  await expect(main(page)).toContainText(/Temperature\s*8\.4 °C/)
  await expect(main(page)).toContainText("Hot")
  await expect(main(page)).toContainText("limit 5.0 °C")
  await expect(main(page).getByRole("img", { name: / over time$/ })).toBeVisible()
  await expect(tiles(page)).toHaveText([/^Door openOff$/, /^Humidity71\.3 %$/, /^Probe 13\.0 °C$/, /^Probe 23\.1 °C$/, /^Probe 33\.2 °C$/])
  // What can be set is shown with its value there, and not a second time as a tile.
  await expect(controls(page)).toContainText("Target temperature")
  const order = [
    (await alert.boundingBox())!.y, (await main(page).boundingBox())!.y, (await tiles(page).first().boundingBox())!.y,
    await top(page, "Controls"), await top(page, "Activity"), await top(page, "Details"),
  ]
  expect(order).toEqual([...order].sort((a, b) => a - b))
  await expectPhoneFit(page)
  await accessible(page)
  // The alert is acknowledged from here.
  await alert.getByRole("button", { name: /^Acknowledge/ }).click()
  await expect.poll(() => state.acknowledgements.length + Number(Boolean(state.alerts.find((one) => one.uuid.endsWith("01"))!.acknowledged_at))).toBeGreaterThan(0)
  expect(state.errors).toEqual([])
})

test("one reading is the main one alone, with no tiles and no controls", async ({ page }) => {
  const state = await setupDevice(page, { count: 1 })
  await page.goto(devicePath)
  await expect(main(page)).toContainText("8.4")
  await expect(tiles(page)).toHaveCount(0)
  await expect(controls(page)).toHaveCount(0)
  await expect(page.getByRole("heading", { name: "Controls" })).toHaveCount(0)
  await expect(page.getByRole("tab")).toHaveText(["Overview", "Data", "Configuration", "Connectivity"])
  expect(state.errors).toEqual([])
})

test("twelve tiles at most, and how many more; Data has them all", async ({ page }) => {
  const state = await setupDevice(page, { count: 31 })
  await page.goto(devicePath)
  await expect(tiles(page)).toHaveCount(12)
  const rest = page.getByRole("link", { name: "All 31 readings 18 more" })
  await expect(rest).toBeVisible()
  // History is asked for what is drawn, not for every reading.
  expect(new Set(state.history).size).toBeLessThanOrEqual(13)
  await rest.click()
  await expect(page).toHaveURL(`${devicePath}/data`)
  const list = page.getByRole("list", { name: "Readings", exact: true })
  await expect(list.getByRole("listitem")).toHaveCount(31)
  await expectPhoneFit(page)
  await accessible(page)
  await page.getByRole("searchbox", { name: "Search readings" }).fill("probe 28")
  await expect(list.getByRole("listitem")).toHaveCount(1)
  await list.getByRole("button", { name: /Probe 28/ }).click()
  await expect(sheet(page, "Probe 28").getByRole("button", { name: "Set thresholds" })).toBeVisible()
  await expectPhoneFit(page)
  expect(state.errors).toEqual([])
})

test("a tile opens its reading: value, chart, limits, and what can be done with it", async ({ page }) => {
  const state = await setupDevice(page)
  state.thresholds = [hot]
  await page.goto(devicePath)
  await tiles(page).getByRole("button", { name: /Humidity/ }).click()
  const humidity = sheet(page, "Humidity")
  await expect(humidity).toContainText("71.3 %")
  await expect(humidity.getByRole("img", { name: / over time$/ })).toBeVisible()
  await expect(humidity).toContainText(/Last 6 h\s*69\.\d to 7\d\.\d %/)
  await expect(humidity).toContainText("None set")
  await expectPhoneFit(page)
  await accessible(page)
  await page.keyboard.press("Escape")
  await expect(humidity).toHaveCount(0)
  // The focus returns to what opened it.
  await expect(tiles(page).getByRole("button", { name: /Humidity/ })).toBeFocused()
  await main(page).getByRole("button", { name: "Temperature" }).click()
  await expect(sheet(page, "Temperature")).toContainText("Hot from 8 °C")
  await sheet(page, "Temperature").getByRole("button", { name: "Add to dashboard" }).click()
  await expect(page.getByRole("dialog")).toHaveCount(1)
  await expect(page.getByRole("dialog")).toContainText("Add to dashboard")
  expect(state.errors).toEqual([])
})

test("the range changes the charts and the sheet", async ({ page }) => {
  const state = await setupDevice(page, { count: 3 })
  await page.goto(devicePath)
  await expect(main(page).getByRole("img", { name: / over time$/ })).toBeVisible()
  const asked = state.history.length
  await page.getByRole("combobox", { name: "Trend range" }).click()
  await page.getByRole("option", { name: "24 h" }).click()
  await expect.poll(() => state.history.length).toBeGreaterThan(asked)
  await tiles(page).getByRole("button", { name: /Humidity/ }).click()
  await expect(sheet(page, "Humidity")).toContainText("Last 24 h")
  expect(state.errors).toEqual([])
})

test("nothing is shown as set before the device reports it (SC-007)", async ({ page }) => {
  const state = await setupDevice(page, { count: 2, controls: ["power", "setpoint", "mode"] })
  state.outcome = null
  await page.goto(`${devicePath}/control`)
  // The address of the former Control tab opens the page at the controls.
  await expect(page.getByRole("tab", { name: "Overview" })).toHaveAttribute("aria-selected", "true")
  await expect(controls(page)).toBeInViewport()
  const power = controls(page).getByRole("switch", { name: /^Power/ })
  await expect(power).toBeChecked()
  await power.click()
  await expect.poll(() => state.sent.length).toBe(1)
  const tile = controls(page).locator('[data-slot="control-tile"]').filter({ hasText: "Power" })
  // Still what the device last reported, and that the new value waits.
  await expect(tile).toContainText("On")
  await expect(tile).toContainText("Setting to Off")
  state.values.power = false
  state.commands[0].status = "observed"
  // "Setting to Off" goes too, which moves up what stands below it.
  await expect(power).not.toBeChecked({ timeout: 15_000 })
  await expect(tile).not.toContainText("Setting to")
  // A number and a choice.
  state.outcome = "observed"
  await controls(page).getByRole("button", { name: "Raise Target temperature" }).click()
  await controls(page).getByRole("button", { name: "Set Target temperature" }).click()
  await expect.poll(() => state.sent.length, { timeout: 10_000 }).toBe(2)
  expect(state.sent[1]).toMatchObject({ value: 22 })
  // Its Set and Cancel go once it is sent, and what stands below moves up.
  await expect(controls(page).getByRole("button", { name: "Set Target temperature" })).toHaveCount(0)
  await controls(page).getByRole("radio", { name: "blink" }).click()
  await expect.poll(() => state.sent.length, { timeout: 10_000 }).toBe(3)
  await expect(controls(page).getByRole("radio", { name: "blink" })).toBeChecked({ timeout: 15_000 })
  await expectPhoneFit(page)
  await accessible(page)
  expect(state.errors).toEqual([])
})

test("an uncertain command says so, and nothing is sent again", async ({ page }) => {
  const state = await setupDevice(page, { count: 1, controls: ["power"] })
  state.outcome = "uncertain"
  await page.goto(`${devicePath}/controls`)
  await controls(page).getByRole("switch", { name: /^Power/ }).click()
  await expect(controls(page)).toContainText("could not be confirmed. It may still have reached the device.", { timeout: 15_000 })
  expect(state.sent).toHaveLength(1)
})

test("without the permission the controls are only read", async ({ page }) => {
  const state = await setupDevice(page, { count: 1, controls: ["power", "mode"], command: false, manage: false })
  await page.goto(devicePath)
  await expect(controls(page)).toContainText("View only. You need permission to send commands.")
  await expect(controls(page).locator("button, input, [role=switch], [role=radio]")).toHaveCount(0)
  // Nor are thresholds, and the sheet says what they are.
  await main(page).getByRole("button", { name: "Temperature" }).click()
  await expect(sheet(page, "Temperature").getByRole("button", { name: /thresholds|dashboard/ })).toHaveCount(0)
  expect(state.errors).toEqual([])
})

test("commands and their history are a screen of their own", async ({ page }) => {
  const state = await setupDevice(page, { count: 1, controls: ["setpoint"] })
  state.commands = [
    { uuid: "k1", parameter_uuid: "b0000000-0000-4000-8000-000000000003", configuration_uuid: "c0000000-0000-4000-8000-000000000001", value: 18, previous_value: 21.5, status: "prepared", actor_name: "Ravi", application: null, created_at: ago(2), confirmed_at: null, completed_at: null, diagnostic: null, origin: null },
  ]
  await page.goto(devicePath)
  await controls(page).getByRole("link", { name: "Commands and history" }).click()
  await expect(page).toHaveURL(`${devicePath}/commands`)
  await expect(page.getByRole("heading", { level: 1, name: "Commands" })).toBeVisible()
  const history = page.getByRole("list", { name: "Command history" }).getByRole("listitem")
  await expect(history).toContainText("Target temperature to 18 °C")
  await expect(history).toContainText("Was 21.5 °C")
  await expect(history.getByRole("button", { name: "Review" })).toBeVisible()
  await expectPhoneFit(page)
  await accessible(page)
  await page.getByRole("link", { name: "Cold room 2" }).click()
  await expect(controls(page)).toBeInViewport()
  expect(state.errors).toEqual([])
})

test("every action of the device is behind More actions, with why one cannot be used", async ({ page }) => {
  const state = await setupDevice(page)
  await page.goto(devicePath)
  await expect(main(page)).toBeVisible()
  await page.getByRole("button", { name: "More actions" }).click()
  const more = page.getByRole("dialog", { name: "More actions" })
  await expect(more.getByRole("button", { name: "Add to dashboard" })).toBeVisible()
  await expect(more.getByRole("button", { name: /^Archive device/ })).toBeDisabled()
  await expect(more).toContainText("Deactivate the device and wait for the runtime to confirm first.")
  await expectPhoneFit(page)
  await accessible(page)
  await more.getByRole("button", { name: "Edit details" }).click()
  await expect(page.getByRole("dialog", { name: /Edit/ })).toBeVisible()
  expect(state.errors).toEqual([])
})

test("an offline device says for how long, and its values are greyed with their age", async ({ page }) => {
  const state = await setupDevice(page, { count: 3, controls: ["power"], device: offline, read: () => ({ quality: "stale", observed_at: ago(42) }) })
  state.online = false
  await page.goto(devicePath)
  await expect(page.locator('[data-slot="entity-status"]')).toContainText("Last seen 42 min ago")
  await expect(page.getByRole("alert").filter({ hasText: "Offline for 42 min" })).toBeVisible()
  await expect(main(page)).toContainText("42 min ago")
  await expect(main(page)).toContainText("Stale")
  await expect(controls(page).getByRole("switch")).toBeDisabled()
  // The screen of commands says it too.
  await page.goto(`${devicePath}/commands`)
  await expect(page.getByRole("heading", { level: 1, name: "Commands" })).toBeVisible()
  await expect(page.getByRole("alert").filter({ hasText: "Offline for 42 min" })).toBeVisible()
  await expectPhoneFit(page)
  await accessible(page)
  expect(state.errors).toEqual([])
})

test("one that never reported, one that is not set up, and a runtime that does not answer", async ({ page }) => {
  const state = await setupDevice(page, { read: () => null, device: { presence: "unseen", last_seen_at: null } })
  await page.goto(devicePath)
  await expect(page.getByText("Waiting for the first reading")).toBeVisible()
  await expect(page.getByRole("link", { name: "How it connects" })).toHaveAttribute("href", `${devicePath}/connectivity`)
  state.available = false
  await page.reload()
  await expect(page.getByText("Live values are unavailable right now")).toBeVisible({ timeout: 15_000 })
  await setupDevice(page, { device: { configurations: [], applied_configuration_uuid: null, last_applied_configuration_uuid: null, lifecycle: "draft", last_seen_at: null, presence: "unseen" } })
  await page.goto(devicePath)
  await expect(page.getByText("Not set up yet")).toBeVisible()
  await page.getByRole("link", { name: "Open configuration" }).click()
  await expect(page.getByRole("tab", { name: "Configuration" })).toHaveAttribute("aria-selected", "true")
})

for (const [width, text] of [[320, 100], [360, 100], [390, 200]] as const)
  test(`it fits ${width} px with ${text}% text`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 })
    const state = await setupDevice(page, { count: 31, alerts: [warm(1, "Cold room 2", { mine: true })], controls: ["power", "setpoint", "mode", "brightness"] })
    state.thresholds = [hot]
    for (const address of ["", "/data", "/commands", "/connectivity"]) {
      await page.goto(devicePath + address)
      await page.addStyleTag({ content: `html{font-size:${text}%}` })
      await expect(page.getByRole("heading", { level: 1 })).toBeVisible()
      if (!address) await expect(main(page).getByRole("img", { name: / over time$/ })).toBeVisible()
      await expectPhoneFit(page)
      // The tab that is open is in sight, however narrow the screen.
      const tab = page.getByRole("tab", { selected: true })
      if (address && (await tab.count())) await expect(tab).toBeInViewport({ ratio: 0.9 })
    }
    expect(state.errors).toEqual([])
  })
