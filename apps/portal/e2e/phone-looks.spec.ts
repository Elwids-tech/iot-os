import { readFileSync } from "node:fs"
import { test, expect, type Page } from "@playwright/test"
import { accessible, base as alertsPath, id, org, warm } from "./support/alerts-mock"
import { dashboardsPath, kindsPath, setupDashboards } from "./support/dashboards-mock"
import { devicePath } from "./support/device-mock"
import { devicesPath, setupDevices } from "./support/devices-mock"
import { expectPhoneFit } from "./support/phone-fit"

/* Every look, palette and theme the portal offers, on a phone's main screens (spec 056, FR-038, SC-008). */

const forge = (key: "iot-forge-dark" | "iot-forge-light", names: string[]) =>
  names.map((name) => ({ name: `Forge ${name}`, stored: { "iot-skin": "forge", theme: key.endsWith("dark") ? "dark" : "light", [key]: name } }))
const older = ["console", "instrument", "flight-deck"].flatMap((skin) => [
  { name: `${skin} light`, stored: { "iot-skin": skin, theme: "light" } },
  ...["dusk", "ink"].map((palette) => ({ name: `${skin} ${palette}`, stored: { "iot-skin": skin, theme: "dark", "iot-palette": palette } })),
])
const looks: { name: string; stored: Record<string, string> }[] = [...forge("iot-forge-dark", ["graphite", "slate", "black"]), ...forge("iot-forge-light", ["mist", "white"]), ...older]

/** Each screen, and what shows that it has loaded. */
type Screen = [name: string, path: string, loaded: (page: Page) => ReturnType<Page["locator"]>]
const screens: Screen[] = [
  ["Home", `/organizations/${org}/home`, (page) => page.getByRole("button", { name: "Acknowledge" }).first()],
  ["Alerts", alertsPath, (page) => page.getByRole("link", { name: /Cold room 2/ }).first()],
  ["an alert", `${alertsPath}/${id(1)}`, (page) => page.getByRole("button", { name: "Acknowledge alert" })],
  ["a device", devicePath, (page) => page.locator("#device-controls").getByRole("switch")],
  ["Dashboards", dashboardsPath, (page) => page.getByRole("link", { name: "Cold chain" })],
  ["a dashboard", kindsPath, (page) => page.getByRole("img", { name: "Temperature gauge" }).first()],
  ["the assistant", `/organizations/${org}/assistant`, (page) => page.getByRole("heading", { name: "What can I help with?" })],
]

/** Devices in every state; its organization has no dashboards, so it is a visit of its own. */
const devices: Screen = ["Devices", devicesPath, (page) => page.getByRole("list", { name: "Devices", exact: true }).getByRole("link").first()]

test.use({ viewport: { width: 390, height: 844 }, hasTouch: true })

for (const { name, stored } of looks)
  test(`${name} passes the accessibility check on every main screen`, async ({ page }) => {
    await page.addInitScript((entries) => entries.forEach(([key, value]) => localStorage.setItem(key, value)), Object.entries(stored))
    const state = await setupDashboards(page, { alerts: [warm(1, "Cold room 2", { mine: true })] })
    const visit = ([screen, path, loaded]: Screen) =>
      test.step(screen, async () => {
        await page.goto(path)
        await expect(loaded(page)).toBeVisible()
        await accessible(page)
        await expectPhoneFit(page)
      })
    for (const screen of screens) await visit(screen)
    await test.step("the menu", async () => {
      await page.getByRole("button", { name: /(^M|, m)enu$/ }).click()
      await expect(page.getByRole("dialog", { name: "Menu" })).toBeVisible()
      await accessible(page)
    })
    await expect(page.locator("html")).toHaveAttribute("data-skin", stored["iot-skin"])
    expect(state.errors).toEqual([])
    await page.unrouteAll({ behavior: "ignoreErrors" })
    const list = await setupDevices(page)
    await visit(devices)
    expect(list.errors).toEqual([])
  })

/* A customer's brand is a name and a logo over these looks: no colour of its own (spec 036). */
const branded = JSON.parse(readFileSync(new URL("../src/lib/__fixtures__/runtime-config.branded.js", import.meta.url), "utf8").replace("window.__IOT_CONFIG__ = ", "").replace(/;\s*$/, ""))
const logo = "data:image/svg+xml;utf8," + encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 400 80"><rect width="400" height="80" fill="#0f766e"/></svg>')
for (const theme of ["dark", "light"])
  test(`a customer's brand passes in ${theme}, at the sign-in page and inside`, async ({ page }) => {
    await page.addInitScript((value) => localStorage.setItem("theme", value), theme)
    await page.route("**/runtime-config.js", (route) => route.fulfill({ contentType: "application/javascript", body: `window.__IOT_CONFIG__ = ${JSON.stringify({ ...branded, VITE_API_URL: "", brand: { ...branded.brand, logo, icon: logo, touch_icon: logo } })};` }))
    const state = await setupDashboards(page, { alerts: [warm(1, "Cold room 2", { mine: true })] })
    for (const [screen, path, loaded] of screens)
      await test.step(screen, async () => {
        await page.goto(path)
        await expect(loaded(page)).toBeVisible()
        await expect(page).toHaveTitle(/Acme/)
        await accessible(page)
        await expectPhoneFit(page)
      })
    await test.step("the sign-in page", async () => {
      await page.route("**/api/v1/me", (route) => route.fulfill({ status: 401, json: { message: "Unauthenticated." } }))
      await page.goto("/")
      await expect(page.getByRole("button", { name: "Sign in", exact: true })).toBeVisible()
      await expect(page.locator("[data-slot=brand-mark]").first()).toBeVisible()
      await accessible(page)
    })
    expect(state.errors).toEqual([])
  })
