import { readFile } from "node:fs/promises"
import { test, expect, type Page } from "@playwright/test"
import { accessible, ago, device } from "./support/alerts-mock"
import { devicesPath, everyState, reads, rooms, setupDevices } from "./support/devices-mock"
import { expectPhoneFit } from "./support/phone-fit"

/* Devices on a phone (spec 056, US4): what each one reads now, without opening it. */

const rows = (page: Page) => page.getByRole("list", { name: "Devices", exact: true }).getByRole("listitem")
const named = (page: Page, name: string) => rows(page).filter({ has: page.getByRole("link", { name, exact: true }) })
const view = (page: Page, name: string) => page.getByRole("radiogroup", { name: "Status" }).getByRole("radio", { name: new RegExp(`^${name}`) })
const more = (page: Page) => page.getByRole("button", { name: "More actions" }).click()

test.use({ viewport: { width: 390, height: 844 }, hasTouch: true })

test("each row says its state, name, place and what it reads, or why it reads nothing", async ({ page }) => {
  const state = await setupDevices(page)
  await page.goto(devicesPath)
  await expect(rows(page)).toHaveCount(9)
  await expect(named(page, "Cold room 2")).toHaveText(/^Online, critical alertCold room 2Cold storeTemperature 8\.4 °C\d+ s$/)
  await expect(named(page, "Compressor 3")).toHaveText(/^OfflineCompressor 3Cold storeOffline42 min$/)
  await expect(named(page, "Air handler 1")).toHaveText(/^OnlineAir handler 1Cold storeTemperature 21\.4 °C\d+ s$/)
  await expect(named(page, "Tank 2 level")).toContainText(/61 %3 h$/)
  await expect(named(page, "Flow meter 4")).toContainText(/11\.2 l\/suncertain, \d+ s$/)
  await expect(named(page, "Boiler 2")).toContainText(/No valid reading2 h$/)
  // "On" says little without what it measures.
  await expect(named(page, "Dock door 3")).toContainText(/Cold store · Door open.*On\d+ s$/)
  await expect(named(page, "Sensor 91")).toContainText(/No readings yet$/)
  await expect(named(page, "Water meter 9")).toContainText(/Not set up$/)
  // One that was never set up is not asked about.
  expect(state.asked[0]).toHaveLength(8)
  await expectPhoneFit(page)
  await accessible(page)
  // A tap on the value opens the device, as one on its name does.
  await named(page, "Cold room 2").getByText("°C").click({ force: true })
  await expect(page).toHaveURL(new RegExp(`/devices/${device(1)}$`))
  expect(state.errors).toEqual([])
})

test("eight devices are in sight at 390 by 844 (SC-003)", async ({ page }) => {
  await setupDevices(page, { devices: rooms(30), waiting: 4 })
  await page.goto(devicesPath)
  await expect(rows(page).first()).toContainText("3.0")
  await expect(page.getByRole("link", { name: "4 new data sources are waiting" })).toBeVisible()
  const bar = (await page.getByRole("navigation", { name: "Main", exact: true }).boundingBox())!.y
  const boxes = await rows(page).evaluateAll((items) => items.map((item) => item.getBoundingClientRect().bottom))
  expect(boxes.filter((bottom) => bottom <= bar).length).toBeGreaterThanOrEqual(8)
})

test("the list does not wait for readings, and nothing moves when they come", async ({ page }) => {
  const state = await setupDevices(page)
  let answer = () => {}
  state.readingsHeld = new Promise((resolve) => (answer = resolve))
  await page.goto(devicesPath)
  await expect(rows(page)).toHaveCount(9)
  // What does not need a reading is said at once.
  await expect(named(page, "Compressor 3")).toContainText("Offline42 min")
  await expect(named(page, "Air handler 1")).not.toContainText("No readings")
  const places = () => rows(page).evaluateAll((items) => items.map((item) => Math.round(item.getBoundingClientRect().top)))
  await expect.poll(() => state.asked.length).toBeGreaterThan(0)
  const before = await places()
  answer()
  await expect(named(page, "Air handler 1")).toContainText("21.4")
  expect(await places()).toEqual(before)
})

test("a row that just joined waits for its reading and is never called silent", async ({ page }) => {
  const state = await setupDevices(page, { devices: rooms(30) })
  await page.goto(devicesPath)
  await expect(named(page, "Room 001")).toContainText("3.0")
  let answer = () => {}
  state.readingsHeld = new Promise((resolve) => (answer = resolve))
  await page.getByRole("button", { name: "Show more" }).click()
  await expect(named(page, "Room 030")).toBeVisible()
  await expect(page.getByText("No readings yet")).toHaveCount(0)
  await expect(named(page, "Room 001")).toContainText("3.0")
  answer()
  await expect(named(page, "Room 030")).toContainText("5.9")
})

test("says once that readings cannot be read, and keeps the devices", async ({ page }) => {
  const state = await setupDevices(page)
  state.available = false
  await page.goto(devicesPath)
  await expect(page.getByText("Readings cannot be read right now. The devices themselves are up to date.")).toBeVisible()
  await expect(named(page, "Air handler 1")).toHaveText(/^OnlineAir handler 1Cold store$/)
  await expect(named(page, "Sensor 91")).not.toContainText("No readings yet")
  await expect(named(page, "Compressor 3")).toContainText("Offline")
  await expectPhoneFit(page)
  await accessible(page)
})

test("views, search, filters and the order stay in the address", async ({ page }) => {
  const state = await setupDevices(page)
  await page.goto(devicesPath)
  await expect(view(page, "All")).toContainText("9")
  await expect(view(page, "Needs setup")).toContainText("1")
  await view(page, "Offline").click()
  await expect(rows(page)).toHaveCount(1)
  await expect(page).toHaveURL(/status=offline/)
  await view(page, "All").click()
  await page.getByRole("searchbox", { name: "Search devices" }).fill("nothing like it")
  await expect(page.getByText("No matching devices")).toBeVisible()
  await expectPhoneFit(page)
  await page.getByRole("button", { name: "Clear filters" }).first().click()
  await expect(rows(page)).toHaveCount(9)
  await page.getByRole("button", { name: "Filters", exact: true }).click()
  const sheet = page.getByRole("dialog", { name: "Filter devices" })
  for (const filter of ["Other statuses", "Lifecycle", "Profile"]) await expect(sheet.getByRole("combobox", { name: filter })).toBeVisible()
  await expect(sheet.getByText("Place, and below")).toBeVisible()
  await sheet.getByRole("button", { name: "Done" }).click()
  await more(page)
  await page.getByRole("button", { name: "Sort: Name, A to Z" }).click()
  const sort = page.getByRole("dialog", { name: "Sort devices" })
  await expectPhoneFit(page)
  await accessible(page)
  await sort.getByText("Name, Z to A").click()
  await expect(page).toHaveURL(/sort=-name/)
  await sort.getByRole("button", { name: "Done" }).click()
  await expect(rows(page).first()).toContainText("Water meter 9")
  expect(state.errors).toEqual([])
})

test("selects devices of several pages, and places, moves or exports them", async ({ page }) => {
  const state = await setupDevices(page, { devices: rooms(30), capabilities: { entities: { view: true, manage: true } } })
  await page.goto(devicesPath)
  await expect(rows(page)).toHaveCount(25)
  await page.getByRole("button", { name: "Show more" }).click()
  await expect(rows(page)).toHaveCount(30)
  await more(page)
  await page.getByRole("button", { name: "Select", exact: true }).click()
  await expect(page.getByRole("heading", { level: 1, name: "Select" })).toBeVisible()
  await page.getByRole("checkbox", { name: "Select Room 001" }).click()
  await page.getByRole("checkbox", { name: "Select Room 030" }).click()
  await expect(page.getByRole("heading", { level: 1, name: "2 selected" })).toBeVisible()
  await expectPhoneFit(page)
  await accessible(page)
  await page.getByRole("button", { name: "Actions for 2 devices" }).click()
  await expect(page.getByRole("menuitem", { name: "Move in the hierarchy…" })).toBeVisible()
  await expect(page.getByRole("menuitem", { name: "Take out of the hierarchy…" })).toBeVisible()
  await expectPhoneFit(page)
  const saved = page.waitForEvent("download")
  await page.getByRole("menuitem", { name: "Export CSV" }).click()
  const csv = await readFile(await (await saved).path(), "utf8")
  expect(csv.split("\n")).toHaveLength(3)
  expect(csv).toContain("Room 030")
  expect(csv).toContain("dev-229")
  await page.getByRole("button", { name: "Select all 30" }).click()
  await expect(page.getByRole("heading", { level: 1, name: "30 selected" })).toBeVisible()
  await page.getByRole("button", { name: "Stop selecting" }).click()
  await expect(page.getByRole("checkbox")).toHaveCount(0)
  await expect(page.getByRole("heading", { level: 1, name: "Devices" })).toBeVisible()
  expect(state.errors).toEqual([])
})

test("a new organization is led to its first device", async ({ page }) => {
  await setupDevices(page, { devices: [], waiting: 1 })
  await page.goto(devicesPath)
  await expect(page.getByText("No devices yet")).toBeVisible()
  await expect(page.getByRole("link", { name: "1 new data source is waiting" })).toHaveAttribute("href", /discovery/)
  await expect(page.getByRole("link", { name: "Add device" })).toHaveCount(2)
  await expectPhoneFit(page)
  await accessible(page)
})

test("somebody who can only look finds no way to add, and archived devices a tap away", async ({ page }) => {
  const [first] = everyState()
  const state = await setupDevices(page, { manage: false, devices: [first, { row: { ...everyState()[2].row, name: "Old sensor", lifecycle: "archived" }, reading: reads(1) }], waiting: 3 })
  await page.goto(devicesPath)
  await expect(rows(page)).toHaveCount(1)
  await expect(page.getByRole("link", { name: "Add device" })).toHaveCount(0)
  await expect(page.getByText(/data sources are waiting/)).toHaveCount(0)
  await expect(page.getByText("1 archived device hidden")).toBeVisible()
  await page.getByRole("button", { name: "Show archived devices" }).click()
  await expect(page).toHaveURL(/lifecycle=all/)
  expect(state.errors).toEqual([])
})

for (const width of [320, 360])
  test(`long names, places and values fit ${width} px, also at 200% text`, async ({ page }) => {
    await page.setViewportSize({ width, height: 780 })
    const long = everyState().map((one, index) => (index ? one : { ...one, row: { ...one.row, name: "Chilled water return temperature sensor on the third floor plant room", entity: { uuid: "p1", name: "Third floor plant room, north side", path: "x" } }, reading: reads(1234567.891, { unit: "kWh/m²", precision: 3 }) }))
    await setupDevices(page, { devices: long, waiting: 3173 })
    await page.goto(devicesPath)
    await expect(rows(page).first()).toContainText("1,234,567.891")
    await expectPhoneFit(page)
    await page.addStyleTag({ content: "html{font-size:200%}" })
    await expectPhoneFit(page)
  })

test("the rows follow the device: a fresh value replaces the old one", async ({ page }) => {
  await page.clock.install()
  const state = await setupDevices(page)
  await page.goto(devicesPath)
  await expect(named(page, "Air handler 1")).toContainText("21.4")
  state.devices[2].reading = reads(22.9, { observed_at: ago(0) })
  await page.clock.runFor(16_000)
  await expect(named(page, "Air handler 1")).toContainText("22.9")
})
