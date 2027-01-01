import { test, expect, type Page } from "@playwright/test"
import AxeBuilder from "@axe-core/playwright"
import type { Dashboard, DashboardWidget } from "@iot-os/api-client"

/** The energy meter card of a Stat panel and its rows (spec 050), on mocked API answers. */
const org = "08b842d4-dbe9-44b7-a82f-8409bf31401a"
const basePath = `/organizations/${org}/dashboards`
const id = (index: number) => `${index}0000000-0000-4000-8000-000000000000`
const parameter = (index: number) => `90000000-0000-4000-8000-00000000000${index}`
const ROLES = ["energy_total", "current_l1", "current_l2", "current_l3", "voltage_l1", "voltage_l2", "voltage_l3"]
const MINUTE = 60_000
/** What the profile says each reading is; `single` is a meter with one phase. */
const mark = (role: string, single?: boolean) => (single || role === "energy_total" ? { role: "total" } : { group: role.slice(-2).toUpperCase() })

type Meter = { name: string; amps: number[]; volts: number[]; today: number; month: number; total: number; before?: number[]; lasted?: number; presence?: string; ago?: number; unmarked?: boolean; without?: string[]; single?: boolean; silent?: boolean }
const METERS: Meter[] = [
  { name: "Transformer 01", amps: [2000, 2040, 1960], volts: [230, 230, 230], today: 60000, month: 900000, total: 20000000 },
  { name: "Compressor 02", amps: [300, 300, 210], volts: [230, 230, 230], today: 7500, month: 120000, total: 5000000, before: [300, 300, 290], lasted: 25 },
  { name: "Compressor 03", amps: [250, 0, 250], volts: [230, 230, 230], today: 2500, month: 35000, total: 1000000, before: [250, 250, 250], lasted: 30 },
  { name: "Compressor 01", amps: [0, 0, 0], volts: [230, 230, 230], today: 500, month: 8000, total: 750000, before: [20, 20, 20], lasted: 400 },
  { name: "Winding 11", amps: [10, 11, 9], volts: [230, 230, 230], today: 0, month: 1500, total: 250000, presence: "offline", ago: 3 * 24 * 60 },
  { name: "Winding 12", amps: [], volts: [], today: 0, month: 0, total: 0, presence: "unseen", silent: true },
  { name: "Panel board", amps: [5, 5, 5], volts: [230, 230, 230], today: 9, month: 90, total: 900, unmarked: true },
  { name: "Compressor 04", amps: [60, 62, 58], volts: [0, 0, 0], today: 900, month: 15000, total: 100000, without: ["voltage"] },
  { name: "Office", amps: [15, 0, 0], volts: [230, 0, 0], today: 25.5, month: 600, total: 4000, single: true, without: ["_l2", "_l3"] },
]
const card = (index: number, size: { w: number; h: number }, x: number, y: number) => ({
  widget: {
    id: `meter-${index}`,
    type: "status",
    title: METERS[index].name,
    description: "Energy meter",
    schema_version: 2,
    config: { preset: "energy_meter", sources: [{ device_uuid: id(index), parameter_uuid: parameter(0), device_name: METERS[index].name, label: "Register 0", unit: "kWh", data_type: "number", precision: null, color: "#2563eb", base: { label: "Normal", color: "#64748b" }, thresholds: [] }] },
  } as DashboardWidget,
  place: { i: `meter-${index}`, x, y, ...size },
})

async function setup(page: Page, cards: ReturnType<typeof card>[]) {
  const dashboard = {
    uuid: "first",
    name: "Energy meters",
    widgets: cards.map((one) => one.widget),
    layouts: { lg: cards.map((one) => one.place) },
    defaults: { range: { mode: "relative", preset: "6h" }, timezone: "utc", refresh: 0 },
    revision: 1,
    tags: [],
    folder: null,
    starred: false,
    last_viewed_at: null,
    created_by: 1,
    created_by_name: "Dashboard operator",
    updated_by_name: null,
    created_at: "2026-09-01T00:00:00Z",
    updated_at: "2026-09-01T00:00:00Z",
  } as unknown as Dashboard
  const saved: Dashboard[] = []
  const history: string[] = []
  const errors: string[] = []
  page.on("pageerror", (error) => errors.push(error.message))
  await page.route("**/up", (route) => route.fulfill({ body: "ok" }))
  await page.route("**/api/**", async (route) => {
    const url = new URL(route.request().url())
    const path = url.pathname
    const json = (data: unknown) => route.fulfill({ json: data })
    const now = Date.now()
    if (path === "/api/v1/me")
      return json({ data: { id: 1, name: "Dashboard operator", email: "operator@example.test", email_verified_at: "2026-01-01", is_super_admin: false, capabilities: { platform_administration: false }, organizations: [{ uuid: org, name: "Acme Manufacturing", slug: "acme", capabilities: { devices: { manage: true, view: true } } }] } })
    if (path.endsWith("/dashboards")) return json({ data: [dashboard] })
    if (path.includes("/dashboards/")) {
      if (route.request().method() === "PUT") {
        Object.assign(dashboard, route.request().postDataJSON(), { revision: dashboard.revision + 1 })
        saved.push(structuredClone(dashboard))
      }
      return json({ data: dashboard })
    }
    if (path.endsWith("/commands")) return json({ data: [] })
    if (path.endsWith("/devices")) return json({ data: METERS.map((one, index) => ({ uuid: id(index), name: one.name })), meta: { current_page: 1, last_page: 1, total: METERS.length } })
    const index = METERS.findIndex((_, at) => path.includes(`/devices/${id(at)}`))
    if (index < 0) return json({ data: [] })
    const meter = METERS[index]
    const values = [meter.total, ...meter.amps, ...meter.volts]
    if (path.endsWith("/measurements/latest"))
      return json({
        data: meter.silent ? [] : ROLES.map((_, at) => ({ parameter_uuid: parameter(at), key: `register_${at}`, label: `Register ${at}`, data_type: "number", unit: at === 0 ? "kWh" : at < 4 ? "A" : "V", value: values[at], quality: "good", received_at: new Date(now - (meter.ago ?? 0) * MINUTE).toISOString(), historical: false })),
        presence: meter.presence ?? "online",
      })
    if (path.endsWith("/measurements/increase")) {
      const from = url.searchParams.get("from")!
      // Today is read by the hour and the month by the day: on the 1st both start at the same time.
      const month = url.searchParams.get("bucket") === "1d"
      return json({ data: { from, to: url.searchParams.get("to"), bucket: url.searchParams.get("bucket"), timezone: "UTC", unit: "kWh", points: meter.silent ? [] : [{ at: from, increase: month ? meter.month : meter.today, samples: meter.today ? 9 : 0, resets: 0, partial: true }] } })
    }
    if (path.endsWith("/measurements/history")) {
      history.push(meter.name)
      const phase = Number(url.searchParams.get("parameter_uuid")!.at(-1)) - 1
      const from = Date.parse(url.searchParams.get("from")!)
      const count = Math.floor((now - from) / (3 * MINUTE))
      return json({ data: [{ configuration_uuid: "c", unit: "A", data_type: "number", points: Array.from({ length: count + 1 }, (_, at) => now - (count - at) * 3 * MINUTE).map((at) => ({ at: new Date(at).toISOString(), value: now - at <= (meter.lasted ?? 1e9) * MINUTE ? meter.amps[phase] : meter.before![phase], count: 1 })) }] })
    }
    return json({
      data: {
        uuid: id(index),
        name: meter.name,
        presence: meter.presence ?? "online",
        applied_configuration_uuid: "c",
        last_applied_configuration_uuid: "c",
        configurations: [{ uuid: "c", revision: 1, definition: { mappings: [], profile_canonical_json: JSON.stringify({ parameters: ROLES.map((role, at) => ({ uuid: parameter(at), key: `register_${at}`, label: `Register ${at}`, data_type: "number", unit: at === 0 ? "kWh" : at < 4 ? "A" : "V", kind: at === 0 ? "counter" : "measurement", ...(meter.unmarked ? {} : { display: mark(role, meter.single) }) })).filter((_, at) => !meter.without?.some((part) => ROLES[at].includes(part))) }) } }],
        retention: { days: 90, source: "platform" },
        reporting_timezone: "UTC",
      },
    })
  })
  return { saved, history, errors }
}

const panel = (page: Page, name: string) => page.locator(".react-grid-item").filter({ has: page.getByRole("button", { name: `Panel menu: ${name}`, exact: true }) })
/** Pixels left under the card's content, inside its panel. Less than 0 is cut off. */
const spare = (body: Element) => {
  const last = body.querySelector('[data-slot="rows-card"]')!.lastElementChild!
  return body.getBoundingClientRect().bottom - last.getBoundingClientRect().bottom
}
const settled = (page: Page) =>
  page.evaluate(() => Promise.all(document.getAnimations().filter((one) => one.effect?.getComputedTiming().iterations !== Infinity).map((one) => one.finished.catch(() => null))).then(() => undefined))
const violations = async (page: Page) => {
  await settled(page)
  const audit = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa"]).analyze()
  return audit.violations.map((one) => ({ id: one.id, nodes: one.nodes.map((node) => node.target) }))
}

const wall = [0, 1, 2, 3, 4, 5].map((index) => card(index, { w: 4, h: 11 }, (index % 3) * 4, Math.floor(index / 3) * 11))

for (const scheme of ["light", "dark"] as const)
  test(`each state of a meter reads as itself (${scheme})`, async ({ page }, info) => {
    await page.addInitScript((value) => localStorage.setItem("theme", value), scheme)
    const { history, errors } = await setup(page, wall)
    await page.goto(`${basePath}/first`)
    const says = async (name: string, ...words: (string | RegExp)[]) => {
      for (const one of words) await expect(panel(page, name)).toContainText(one)
    }
    await says("Transformer 01", "60,000", "2,040", "Phases are even, within 2%", "1,380", "900,000", "Live", "Meter total 20,000,000 kWh")
    await says("Compressor 02", "L3 carries 22% less than the average", /For (24|25) min/, "186")
    await says("Compressor 03", "L2 has no current", /Since .*\d\d:\d\d, while L1 and L3 carry load/, "115")
    await says("Compressor 01", /No load since .*\d\d:\d\d\. The meter is reporting\./, "500")
    await says("Winding 11", /Last readings, .*\d\d:\d\d/, "Device offline", "Meter total 250,000 kWh")
    await says("Winding 12", "Waiting for first data")
    // No reading today is a dash, not a use of 0.
    await expect(panel(page, "Winding 11")).not.toContainText(/\b0\s*kWh/)
    await expect(page.locator("html")).toHaveClass(scheme === "dark" ? /dark/ : /^(?!.*dark)/)
    // Only the meters whose sentence says since when ask for their past.
    expect([...new Set(history)].sort()).toEqual(["Compressor 01", "Compressor 02", "Compressor 03"])
    // Nothing is cut off or scrolls at the size a new card has.
    for (const one of wall)
      expect(await panel(page, one.widget.title).locator('[data-slot="widget-body"]').evaluate(spare), one.widget.title).toBeGreaterThanOrEqual(4)
    await page.screenshot({ path: info.outputPath(`meters-${scheme}.png`) })
    expect(await violations(page)).toEqual([])
    expect(errors).toEqual([])
  })

test("the cards stay whole on a phone and at the small size", async ({ page }, info) => {
  await setup(page, [card(1, { w: 3, h: 6 }, 0, 0), card(2, { w: 3, h: 6 }, 3, 0), card(4, { w: 3, h: 6 }, 6, 0)])
  await page.goto(`${basePath}/first`)
  await expect(panel(page, "Compressor 02")).toContainText("L3 22% below average")
  await expect(panel(page, "Winding 11")).toContainText("Last readings")
  for (const name of ["Compressor 02", "Compressor 03", "Winding 11"])
    expect(await panel(page, name).locator('[data-slot="widget-body"]').evaluate(spare), name).toBeGreaterThanOrEqual(4)
  await settled(page)
  await page.screenshot({ path: info.outputPath("small.png") })

  await page.setViewportSize({ width: 390, height: 2100 })
  await setup(page, wall)
  await page.reload()
  await expect(panel(page, "Compressor 02")).toContainText("L3 carries 22% less than the average")
  const width = await panel(page, "Compressor 02").evaluate((one) => one.clientWidth)
  expect(width).toBeGreaterThan(320)
  for (const one of wall)
    expect(await panel(page, one.widget.title).locator('[data-slot="widget-body"]').evaluate(spare), one.widget.title).toBeGreaterThanOrEqual(4)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)
  await settled(page)
  await page.screenshot({ path: info.outputPath("phone.png") })
})

test("a marked meter offers its card first, and the editor sets its limit", async ({ page }, info) => {
  const { saved, errors } = await setup(page, [card(0, { w: 4, h: 11 }, 0, 0)])
  await page.goto(`${basePath}/first`)
  await page.getByRole("button", { name: "Edit dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Add panel below", exact: true }).click()
  const dialog = page.getByRole("dialog", { name: "Add panel" })
  await dialog.getByRole("button", { name: "Compressor 02", exact: true }).click()
  await dialog.getByRole("button", { name: /Energy meter/ }).first().click()
  await expect(dialog.getByRole("article").first()).toHaveAccessibleName(/Energy meter/)
  await settled(page)
  await page.screenshot({ path: info.outputPath("picker.png") })
  await dialog.getByRole("article").first().getByRole("button", { name: "Customize", exact: true }).click()

  await expect(page.getByRole("radio", { name: "Energy meter", exact: true })).toBeChecked()
  const limit = page.getByRole("spinbutton", { name: /^From/ })
  await limit.fill("15")
  await settled(page)
  await expect(limit).toHaveValue("15")
  await page.screenshot({ path: info.outputPath("editor.png") })
  expect(await violations(page)).toEqual([])
  await page.getByRole("button", { name: "Apply to dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Save dashboard", exact: true }).click()
  await expect.poll(() => saved.length).toBe(1)
  const added = saved[0].widgets.at(-1)!
  expect(added.config).toMatchObject({ preset: "energy_meter", compare_limit: 15 })
  expect(added.config.sources.map((one) => one.parameter_uuid)).toEqual(ROLES.map((_, index) => parameter(index)))
  expect(saved[0].layouts.lg?.at(-1)).toMatchObject({ w: 4, h: 11 })
  expect(errors).toEqual([])
})

test("a limit under one percent is typed as any other", async ({ page }) => {
  const { saved, errors } = await setup(page, [card(1, { w: 4, h: 11 }, 0, 0)])
  await page.goto(`${basePath}/first`)
  await page.getByRole("button", { name: "Edit dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Panel menu: Compressor 02", exact: true }).click()
  await page.getByRole("menuitem", { name: /^Edit/ }).click()
  const limit = page.getByRole("spinbutton", { name: /^From/ })
  await limit.click()
  await page.keyboard.press("ControlOrMeta+A")
  // The 0 it starts with is not yet a limit, and not "off": the field stays, and cannot be applied.
  await page.keyboard.type("0")
  await expect(limit).toHaveValue("0")
  await expect(page.getByRole("switch", { name: /phase/i })).toBeChecked()
  await expect(page.getByText("The limit must be more than 0 and at most 100 percent.")).toBeVisible()
  await page.keyboard.type(".5")
  await expect(limit).toHaveValue("0.5")
  await page.getByRole("button", { name: "Apply to dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Save dashboard", exact: true }).click()
  await expect.poll(() => saved.length).toBe(1)
  expect(saved[0].widgets[0].config).toMatchObject({ compare_limit: 0.5 })
  expect(errors).toEqual([])
})

test("a meter without marks says what to do, and its readings can stand in rows", async ({ page }, info) => {
  const { saved, errors } = await setup(page, [card(6, { w: 4, h: 11 }, 0, 0)])
  await page.goto(`${basePath}/first`)
  await expect(panel(page, "Panel board")).toContainText("Phases are not marked")
  await page.getByRole("button", { name: "Edit dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Add panel below", exact: true }).click()
  const dialog = page.getByRole("dialog", { name: "Add panel" })
  await dialog.getByRole("button", { name: "Panel board", exact: true }).click()
  await expect(dialog.getByRole("button", { name: /Energy meter/ })).toHaveCount(0)
  for (const index of [1, 2, 3, 4]) await dialog.getByRole("checkbox", { name: new RegExp(`Register ${index}`) }).click()
  await dialog.getByRole("article", { name: /^Stat/ }).getByRole("button", { name: "Customize", exact: true }).click()
  await page.getByRole("radio", { name: "Rows", exact: true }).click()
  await page.getByRole("button", { name: /new row.*Register 3|Register 3.*new row/i }).click()
  await page.getByRole("textbox", { name: "Name of row 1" }).fill("Supply")
  await page.getByRole("checkbox", { name: "Bars in row 1" }).click()
  await settled(page)
  await page.screenshot({ path: info.outputPath("rows.png") })
  await page.getByRole("button", { name: "Apply to dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Save dashboard", exact: true }).click()
  await expect.poll(() => saved.length).toBe(1)
  const added = saved[0].widgets.at(-1)!
  expect(added.config.layout).toBe("rows")
  expect(added.config.rows).toEqual([{ label: "Supply", bar: true }])
  // The bars compare the two currents of the first row; the second has none.
  await expect(panel(page, added.title).locator('[data-slot="rows-bar"]')).toHaveCount(2)
  await expect(panel(page, added.title).getByRole("list", { name: "Supply" })).toContainText("Register 1")
  expect(added.config.sources.map((one) => one.row)).toEqual([1, 1, 2, 2])
  expect(errors).toEqual([])
})

test("a smaller meter leaves out what it does not measure", async ({ page }, info) => {
  const { errors } = await setup(page, [card(7, { w: 4, h: 11 }, 0, 0), card(8, { w: 4, h: 11 }, 4, 0), card(8, { w: 3, h: 6 }, 8, 0)].map((one, index) => (index === 2 ? { ...one, widget: { ...one.widget, id: "small", title: "Office, small" }, place: { ...one.place, i: "small" } } : one)))
  await page.goto(`${basePath}/first`)
  const plain = panel(page, "Compressor 04")
  await expect(plain).toContainText("Phases are even, within 3.3%")
  for (const gone of ["Voltage", "Apparent power"]) await expect(plain).not.toContainText(gone)
  const office = panel(page, "Office")
  for (const said of ["25.5", "15.0", "230", "3.45", "Live"]) await expect(office).toContainText(said)
  await expect(office).not.toContainText(/L1|Phases|average/)
  for (const name of ["Compressor 04", "Office", "Office, small"])
    expect(await panel(page, name).locator('[data-slot="widget-body"]').evaluate(spare), name).toBeGreaterThanOrEqual(4)
  await settled(page)
  await page.screenshot({ path: info.outputPath("smaller.png") })
  expect(await violations(page)).toEqual([])
  expect(errors).toEqual([])
})

test("a profile says what a reading is of its device", async ({ page }, info) => {
  const profile = "55555555-5555-4555-8555-555555555555"
  const saved: { display_config: Record<string, unknown> | null }[] = []
  const errors: string[] = []
  page.on("pageerror", (error) => errors.push(error.message))
  const context = { uuid: org, name: "Acme Manufacturing", slug: "acme", capabilities: { manage_administration: false, devices: { view: true, manage: true }, device_profiles: { view_any: true, view: true, create: true, update: true, delete_draft: true, validate: false, publish: true }, features: {} } }
  const reading = { uuid: parameter(1), key: "register_1", label: "Register 1", description: null, kind: "measurement", data_type: "number", format: null, unit: "A", unit_quantity: "current", parameter_group_uuid: null, reports_state: true, accepts_command: false, sort_order: 0, validation_logic: null, display_config: { precision: 1 }, reporting_config: null, counter_config: null, ingress_conversion: null, published: false, calculation: null }
  await page.route("**/up", (route) => route.fulfill({ body: "ok" }))
  await page.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname
    const json = (data: unknown) => route.fulfill({ json: { data } })
    if (path === "/api/v1/me") return json({ id: 1, name: "Operator", email: "operator@example.test", email_verified_at: "2026-01-01", capabilities: { platform_administration: false }, organizations: [context] })
    if (path.endsWith("/context")) return json(context)
    if (path.endsWith("/units")) return json({ version: 1, units: [{ symbol: "A", name: "ampere", quantity: "current", aliases: [] }] })
    if (path.includes(`/parameters/${reading.uuid}`)) {
      saved.push(route.request().postDataJSON())
      return json({ ...reading, ...route.request().postDataJSON() })
    }
    if (path.endsWith(`/device-profiles/${profile}`))
      return json({ uuid: profile, code: "meter", name: "Meter", description: null, category: null, status: "draft", revision: 0, draft_revision: 1, definition_hash: null, published_at: null, extensions: null, updated_at: "2026-12-01T00:00:00Z", parameters_count: 1, devices_count: 0, parameter_groups: [], parameters: [reading], calculations: [], alarm_templates: [], active_artifact: null })
    return route.fulfill({ json: { data: [], meta: { current_page: 1, last_page: 1, total: 0 } } })
  })
  await page.goto(`/organizations/${org}/device-profiles/${profile}/parameters`)
  await page.getByRole("button", { name: "Edit Register 1" }).click()
  await page.getByRole("tab", { name: "Behavior" }).click()
  const stands = page.getByRole("combobox", { name: "Stands for" })
  const choose = async (name: string) => {
    await stands.click()
    await page.getByRole("option", { name }).click()
  }
  await choose("The whole device")
  await expect(page.getByRole("textbox", { name: "Group", exact: true })).toHaveCount(0)
  // From the whole device to a group in one step: both keys change together.
  await choose("One of a group, such as a phase")
  await page.getByRole("textbox", { name: "Group", exact: true }).fill("L1")
  await stands.scrollIntoViewIfNeeded()
  await settled(page)
  await page.screenshot({ path: info.outputPath("profile.png") })
  expect(await violations(page)).toEqual([])
  await page.getByRole("button", { name: /^Save/ }).click()
  await expect.poll(() => saved.at(-1)?.display_config).toEqual({ precision: 1, group: "L1" })
  expect(errors).toEqual([])
})
