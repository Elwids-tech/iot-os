import { test, expect, type Page } from "@playwright/test"
import AxeBuilder from "@axe-core/playwright"
import { deviceId, LONG_LABEL, mockControls, org, parameters, pastCommand } from "./support/controls-mock"
import { expectPhoneFit } from "./support/phone-fit"

// Every kind of device control as a tile, against a mocked API: nothing here reaches a device.
const dashboard = `/organizations/${org}/dashboards/controls`
const tile = (page: Page, name: string) => page.locator('[data-slot="control-tile"]').filter({ has: page.getByText(name, { exact: true }) })
const bar = (page: Page) => page.locator('[data-slot="control-bar"]')
const colour = (page: Page) => page.getByRole("button", { name: /^Color:/ })

const axe = async (page: Page, within = ".device-controls-container") => {
  await page.evaluate(() => Promise.all(document.getAnimations().filter((a) => a.effect?.getTiming().iterations !== Infinity).map((a) => a.finished.catch(() => undefined))))
  expect((await new AxeBuilder({ page }).include(within).analyze()).violations).toEqual([])
}
const theme = (page: Page, name: "dark" | "light") => page.addInitScript((value) => localStorage.setItem("theme", value), name)

test("a picked colour is sent once, on Set, and the bar keeps the reported one until the device has it", async ({ page }) => {
  const mock = await mockControls(page, { keys: ["color", "power"] })
  await page.goto(dashboard)
  await expect(colour(page)).toHaveText("#2F80ED")
  await colour(page).click()
  const picker = page.getByRole("dialog", { name: "Color" })
  await expect(picker.getByText("Now")).toHaveCount(0)
  await picker.getByRole("button", { name: "Orange" }).click()
  await expect(picker.getByRole("textbox")).toHaveValue("#E8710A")
  await expect(picker.getByRole("button", { name: "Orange" })).toHaveAttribute("aria-pressed", "true")
  await expect(picker).toContainText("Now #2F80ED")
  // Dragging over the colours is choosing, not sending.
  const area = (await picker.locator('[data-slot="color-area"]').boundingBox())!
  await page.mouse.move(area.x + 20, area.y + 20)
  await page.mouse.down()
  await page.mouse.move(area.x + area.width / 2, area.y + 30, { steps: 6 })
  await page.mouse.up()
  await expect(picker.getByRole("textbox")).not.toHaveValue("#E8710A")
  const chosen = await picker.getByRole("textbox").inputValue()
  expect(mock.sent).toEqual([])

  await picker.getByRole("button", { name: "Set Color" }).click()
  await expect(picker).toHaveCount(0)
  await expect(tile(page, "Color")).toContainText(`Setting to ${chosen}…`)
  await expect(colour(page)).toHaveText("#2F80ED")
  await expect(colour(page)).toHaveText(chosen)
  await expect(tile(page, "Color").getByRole("status")).toHaveCount(0)
  expect(mock.sent).toEqual([{ parameter_uuid: parameters.color.uuid, value: chosen }])
  expect(mock.errors).toEqual([])
})

test("the colour picker works with the keyboard alone, and Escape sends nothing", async ({ page }) => {
  const mock = await mockControls(page, { keys: ["color"] })
  await page.goto(dashboard)
  await colour(page).focus()
  await page.keyboard.press("Enter")
  const code = page.getByRole("textbox", { name: "Color, as a code" })
  await expect(code).toBeFocused()
  await code.fill("#12345")
  await page.keyboard.press("Enter")
  await expect(page.getByRole("alert")).toHaveText("Enter a colour as #RRGGBB.")
  await expect(code).toHaveAttribute("aria-invalid", "true")
  await code.fill("ff0000")
  await expect(page.getByRole("alert")).toHaveCount(0)
  await page.keyboard.press("Tab")
  await expect(page.getByRole("slider", { name: "Saturation" })).toBeFocused()
  await expect(page.getByRole("slider", { name: "Saturation" })).toHaveAttribute("aria-valuetext", "100 %, red")
  await page.keyboard.press("Shift+ArrowLeft")
  await page.keyboard.press("Shift+ArrowDown")
  await expect(code).toHaveValue("#E61717")
  await page.getByRole("slider", { name: "Hue" }).press("End")
  await expect(page.getByRole("slider", { name: "Hue" })).toHaveAttribute("aria-valuetext", "359°, red")
  await page.keyboard.press("Escape")
  await expect(page.getByRole("dialog")).toHaveCount(0)
  await expect(colour(page)).toBeFocused()
  await expect(colour(page)).toHaveText("#2F80ED")

  await page.keyboard.press("Enter")
  await code.fill("#00ff00")
  await page.keyboard.press("Enter")
  await expect.poll(() => mock.sent.map((s) => s.value)).toEqual(["#00FF00"])
})

test("letting go of a bar sends once; scrolling past it, arrow keys and leaving a field send nothing", async ({ page }) => {
  const mock = await mockControls(page, { keys: ["brightness", "setpoint", "interval", "message"] })
  await page.goto(dashboard)
  const box = (await bar(page).boundingBox())!
  const at = (share: number) => [box.x + 7 + share * (box.width - 14), box.y + box.height / 2] as const

  // A finger that turns out to scroll the page: the browser cancels the drag.
  await bar(page).evaluate((element, [x, y]) => {
    const event = (type: string) => element.dispatchEvent(new PointerEvent(type, { bubbles: true, pointerId: 1, pointerType: "touch", isPrimary: true, button: 0, clientX: x, clientY: y }))
    element.setPointerCapture = () => {}
    event("pointerdown")
    event("pointermove")
    event("pointercancel")
  }, at(0.1))
  const brightness = page.getByRole("spinbutton", { name: "Brightness (%)" })
  await expect(brightness).toHaveValue("64")

  await page.mouse.move(...at(0.64))
  await page.mouse.down()
  await page.mouse.move(...at(0.8), { steps: 5 })
  await expect(brightness).toHaveValue("80")
  await expect(tile(page, "Brightness")).toContainText("Now 64 %")
  await expect(tile(page, "Brightness")).toContainText("Sent when you let go")
  expect(mock.sent).toEqual([])
  await page.mouse.up()
  // The figure is the device's again until it reports 80; a mark on the bar shows where it is going.
  await expect(tile(page, "Brightness")).toContainText("Setting to 80 %…")
  await expect(brightness).toHaveValue("64")
  await expect(page.locator('[data-slot="control-target"]')).toBeVisible()
  await expect(brightness).toHaveValue("80")
  expect(mock.sent).toEqual([{ parameter_uuid: parameters.brightness.uuid, value: 80 }])

  const slider = page.getByRole("slider", { name: "Brightness" })
  for (let i = 0; i < 3; i++) await slider.press("ArrowRight")
  await expect(slider).toHaveAttribute("aria-valuetext", "83 %")
  await slider.press("Escape")
  await expect(brightness).toHaveValue("80")

  const message = page.getByRole("textbox", { name: "Display message" })
  await message.fill("Back at 14:00")
  await message.blur()
  await brightness.fill("20")
  await brightness.blur()
  await page.waitForTimeout(300)
  expect(mock.sent).toHaveLength(1)
  await page.getByRole("button", { name: "Cancel Brightness" }).click()
  await page.getByRole("button", { name: "Set Display message" }).click()
  await expect.poll(() => mock.sent.length).toBe(2)
  expect(mock.sent[1].value).toBe("Back at 14:00")
  expect(mock.errors).toEqual([])
})

test("a stepped number keeps to its steps and limits and is sent as one value", async ({ page }) => {
  const mock = await mockControls(page, { keys: ["setpoint"] })
  await page.goto(dashboard)
  const value = page.getByRole("spinbutton", { name: "Target temperature (°C)" })
  const raise = page.getByRole("button", { name: "Raise Target temperature" })
  await expect(tile(page, "Target temperature")).toContainText("16 to 28 °C")
  await raise.click()
  await raise.click()
  await expect(value).toHaveValue("22.5")
  await expect(tile(page, "Target temperature")).toContainText("Now 21.5 °C")
  await value.press("ArrowDown")
  await expect(value).toHaveValue("22")
  await value.fill("40")
  await value.press("Enter")
  await expect(page.getByRole("alert")).toHaveText("Enter a value no greater than 28.")
  await expect(value).toHaveValue("40")
  await value.fill("28")
  await expect(raise).toHaveAttribute("aria-disabled", "true")
  await page.getByRole("button", { name: "Set Target temperature" }).click()
  await expect(value).toHaveValue("21.5")
  await expect(value).toHaveValue("28")
  expect(mock.sent).toEqual([{ parameter_uuid: parameters.setpoint.uuid, value: 28 }])
})

test("each control says its value once, and what became of the last change", async ({ page }) => {
  const mock = await mockControls(page, { columns: "3" })
  mock.commands = [
    pastCommand("power", false, "pending"),
    pastCommand("brightness", 80, "sent"),
    pastCommand("mode", "blink", "pending"),
    pastCommand("color", "#E24B4A", "pending"),
    pastCommand("setpoint", 24, "timed_out", "No matching live state was observed before the execution deadline."),
    pastCommand("message", "Hello", "failed", "The device refused the value."),
    pastCommand("scene", "Night", "uncertain"),
    pastCommand("interval", 60, "failed", "Late, but the device reports it."),
  ]
  await page.goto(dashboard)
  await expect(tile(page, "Power")).toContainText("Setting to Off…")
  await expect(page.getByRole("switch", { name: "Power" })).toBeChecked()
  await expect(page.getByRole("switch", { name: "Power" })).toBeDisabled()
  await expect(page.getByRole("radio", { name: "solid" })).toBeChecked()
  await expect(tile(page, "Target temperature").getByRole("alert")).toHaveText(/^Not set to 24 °C\. The device did not confirm it in time\. .+ ago$/)
  await expect(tile(page, "Display message").getByRole("alert")).toHaveText(/^Not set to “Hello”\. The device refused the value\./)
  await expect(tile(page, "Scene").getByRole("alert")).toHaveText(/^Setting to Night could not be confirmed\. It may still have reached the device\./)
  await expect(tile(page, "Reporting interval").getByRole("alert")).toHaveCount(0)
  // The colour is one bar: no second field, swatch or native picker beside it.
  await expect(tile(page, "Color").locator("input")).toHaveCount(0)
  await expect(tile(page, "Color").getByText("#2F80ED")).toHaveCount(1)
  await expect(tile(page, "Brightness").locator("input:not([type=range])")).toHaveCount(1)
})

test("offline is said once for the device, with the last values and nothing to press", async ({ page }) => {
  const mock = await mockControls(page, { columns: "3" })
  mock.online = false
  await page.goto(dashboard)
  await expect(page.getByText("Offline", { exact: true })).toHaveCount(1)
  await expect(page.getByText(/Nothing can be sent until it is back/)).toHaveCount(1)
  await expect(page.getByRole("switch", { name: "Power" })).toBeDisabled()
  await expect(page.getByRole("button", { name: "Raise Target temperature" })).toBeDisabled()
  await expect(page.getByRole("slider", { name: "Brightness" })).toBeDisabled()
  await expect(page.getByRole("radiogroup", { name: "Mode" }).getByRole("radio").first()).toBeDisabled()
  await colour(page).click({ force: true })
  await expect(page.getByRole("dialog")).toHaveCount(0)
  await page.getByRole("spinbutton", { name: "Brightness (%)" }).press("ArrowUp")
  await expect(page.getByRole("spinbutton", { name: "Brightness (%)" })).toHaveValue("64")
  expect(mock.sent).toEqual([])
})

for (const mode of ["dark", "light"] as const)
  test(`every state is accessible in the ${mode} theme`, async ({ page }) => {
    await theme(page, mode)
    const mock = await mockControls(page, { columns: "3", labels: { setpoint: LONG_LABEL } })
    mock.commands = [pastCommand("mode", "blink", "pending"), pastCommand("message", "Hello", "failed", "The device refused the value.")]
    await page.goto(dashboard)
    await expect(tile(page, "Mode")).toContainText("Setting to blink…")
    await axe(page)
    await colour(page).click()
    await axe(page, '[role="dialog"]')
    await page.keyboard.press("Escape")
    mock.commands = []
    mock.state = { color: "#FFFFFF" }
    await expect(page.getByText("No reading yet")).toHaveCount(8)
    await axe(page)
    mock.online = false
    await expect(page.getByText("Offline", { exact: true })).toBeVisible()
    await axe(page)
  })

test("on a phone the picker is a sheet, targets suit a finger, and nothing scrolls sideways", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  const mock = await mockControls(page, { columns: "3", labels: { setpoint: LONG_LABEL } })
  await page.goto(dashboard)
  await expect(colour(page)).toBeVisible()
  await expectPhoneFit(page)
  expect(
    await bar(page).evaluate((element) => {
      const box = element.getBoundingClientRect()
      const hits = (y: number) => element.contains(document.elementFromPoint(box.left + box.width / 2, y))
      return hits(box.top - 3) && hits(box.bottom + 3)
    }),
    "a finger just off the bar still takes it",
  ).toBe(true)
  await page.getByRole("button", { name: "Raise " + LONG_LABEL }).click()
  await expectPhoneFit(page)
  await colour(page).click()
  const sheet = page.getByRole("dialog", { name: "Color" })
  // The keyboard stays away until somebody wants to type the code.
  await expect(sheet.getByRole("textbox")).not.toBeFocused()
  await expectPhoneFit(page)
  const box = (await sheet.boundingBox())!
  expect(box.y).toBeGreaterThan(0)
  expect(Math.round(box.y + box.height)).toBe(844)
  await sheet.getByRole("button", { name: "Green" }).click()
  await sheet.getByRole("button", { name: "Set Color" }).click()
  await expect(sheet).toHaveCount(0)
  await expect.poll(() => mock.sent).toEqual([{ parameter_uuid: parameters.color.uuid, value: "#34C759" }])
  expect(mock.errors).toEqual([])
})

test("the largest and smallest figures are never cut in a narrow tile", async ({ page }) => {
  const mock = await mockControls(page, { keys: ["setpoint", "interval", "brightness"], width: 2 })
  mock.state = { ...mock.state, interval: 86400, setpoint: 21.25 }
  await page.goto(dashboard)
  await expect(page.getByRole("spinbutton", { name: "Reporting interval (s)" })).toHaveValue("86400")
  expect(
    await page.locator('[data-slot="control-tile"]').evaluateAll((tiles) => tiles.filter((tile) => tile.scrollWidth > tile.clientWidth + 1).length),
  ).toBe(0)
  expect(
    await page.locator('input[data-slot="control-value"]').evaluateAll((inputs) => inputs.filter((input) => input.scrollWidth > input.clientWidth + 1).length),
  ).toBe(0)
})

test("Set device state proposes with the same controls and sends nothing by itself", async ({ page }) => {
  const mock = await mockControls(page)
  const prepared: unknown[] = []
  await page.route("**/api/**/commands", async (route) => {
    if (route.request().method() !== "POST") return route.fallback()
    prepared.push(route.request().postDataJSON().value)
    await route.fulfill({ status: 201, json: { data: { ...pastCommand("setpoint", prepared.at(-1), "prepared"), uuid: "prepared" } } })
  })
  await page.goto(`/organizations/${org}/devices/${deviceId}/control`)
  const pick = async (name: string) => {
    await page.getByRole("combobox", { name: "Control parameter" }).click()
    await page.getByRole("option", { name, exact: true }).click()
  }
  const prepare = page.getByRole("button", { name: "Prepare command" })
  const form = page.locator("form").filter({ has: prepare })
  await pick("Power")
  await expect(form.getByRole("switch", { name: "Proposed value" })).not.toBeChecked()
  await expect(prepare).toBeEnabled()
  await pick("Target temperature")
  await expect(prepare).toBeDisabled()
  const value = form.getByRole("spinbutton", { name: "Proposed value (°C)" })
  await value.fill("12")
  await expect(form.getByRole("alert")).toHaveText("Enter a value of at least 16.")
  await expect(prepare).toBeDisabled()
  await value.fill("22.5")
  await expect(form.getByRole("alert")).toHaveCount(0)
  await prepare.click()
  await expect(page.getByRole("alertdialog")).toContainText("set to 22.5")
  expect(prepared).toEqual([22.5])
  expect(mock.sent).toEqual([])
  expect(mock.errors).toEqual([])
})

test("an automation step sets the same controls into its draft", async ({ page }) => {
  const mock = await mockControls(page)
  const flow = "38b842d4-dbe9-44b7-a82f-8409bf314a01"
  const configuration = "34444444-4444-4444-8444-444444444444"
  const saved: any[] = []
  const steps = { schema_version: "automation-workflow.v2", bindings: [], edges: [{ source: "when", source_port: "out", target: "set", target_port: "in" }],
    nodes: [{ id: "when", type: "source.schedule.v1", config: {} }, { id: "set", type: "action.command.v1", config: { cooldown_seconds: 60 } }] }
  const type = (name: string, label: string, inputs: object, outputs: object) => ({ type: name, label, inputs, outputs, config_schema: {}, stateful: false, permissions: [], simulation: true })
  const automation = { uuid: flow, name: "Evening light", draft_revision: 1, definition_hash: "a", layout: null, layout_revision: 0, deployment_generation: 0, deployment_status: "draft", archived_at: null, moved_to: null, commands_held: null, alert_mute: null }
  await page.route("**/api/**/dag/**", (route) => {
    const path = new URL(route.request().url()).pathname
    if (path.endsWith("/dag/settings")) return route.fulfill({ json: { data: { enabled: true, stopped: false, revision: 1 } } })
    if (path.endsWith("/dag/node-types")) return route.fulfill({ json: { data: [type("source.schedule.v1", "Schedule", {}, { out: "boolean" }), type("action.command.v1", "Set device state", { in: "boolean" }, {})] } })
    if (path.endsWith("/dag/validate")) return route.fulfill({ json: { valid: true, diagnostics: [] } })
    if (path.endsWith("/dag/resources"))
      return route.fulfill({ json: { data: [{ device_uuid: deviceId, name: "Lamp 1", configuration_uuid: configuration, generation: 1, parameters: Object.values(parameters) }], meta: { current_page: 1, last_page: 1, total: 1 } } })
    return route.fallback()
  })
  await page.route(`**/api/**/workflows/${flow}*`, (route) => {
    if (route.request().method() !== "GET") saved.push(route.request().postDataJSON())
    return route.fulfill({ json: { data: { ...automation, workflow: steps } } })
  })
  await page.goto(`/organizations/${org}/automation/${flow}`)
  await page.locator('.react-flow__node[data-id="set"]').click()
  await page.getByRole("combobox", { name: "Device", exact: true }).click()
  await page.getByRole("option", { name: "Lamp 1" }).click()

  await page.getByRole("checkbox", { name: "Set Power" }).click()
  await page.getByRole("switch", { name: "Power" }).click()
  await expect(page.getByRole("switch", { name: "Power" })).toBeChecked()

  await page.getByRole("checkbox", { name: "Set Target temperature" }).click()
  const temperature = page.getByRole("spinbutton", { name: "Target temperature (°C)" })
  await expect(temperature).toHaveValue("16")
  await temperature.fill("21.")
  await expect(temperature).toHaveValue("21.")
  await temperature.fill("99")
  await expect(page.getByRole("alert").filter({ hasText: "Enter a value no greater than 28." })).toBeVisible()
  await temperature.fill("21.5")
  await page.getByRole("button", { name: "Raise Target temperature" }).click()
  await expect(temperature).toHaveValue("22")

  await page.getByRole("checkbox", { name: "Set Color" }).click()
  await colour(page).click()
  await page.getByRole("button", { name: "Warm white" }).click()
  // Every change is in the draft already, so there is nothing to Set or to cancel.
  await expect(page.getByRole("button", { name: "Set Color" })).toHaveCount(0)
  await axe(page, '[data-slot="popover-content"]')
  await page.getByRole("button", { name: "Done" }).click()
  await expect(colour(page)).toHaveText("#FFD6A1")

  await page.getByRole("button", { name: /^Save/ }).first().click()
  await expect.poll(() => saved.length).toBeGreaterThan(0)
  const settings = saved[0].workflow.nodes.find((node: any) => node.id === "set").config.settings
  expect(Object.values(settings)).toEqual([true, 22, "#FFD6A1"])
  expect(mock.sent).toEqual([])
  expect(mock.errors).toEqual([])
})
