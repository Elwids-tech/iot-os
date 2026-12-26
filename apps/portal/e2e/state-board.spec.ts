import { test, expect, type Page } from "@playwright/test"
import AxeBuilder from "@axe-core/playwright"
import type { BoardStates, BoardStatesQuery, BoardStateKind, Dashboard, DashboardWidget } from "@iot-os/api-client"

/** The board and the wall of a State history (spec 051), on mocked API answers with invented times. */
const org = "08b842d4-dbe9-44b7-a82f-8409bf31401a"
const basePath = `/organizations/${org}/dashboards`
const id = (index: number) => `${index + 1}0000000-0000-4000-8000-000000000000`
const parameter = "90000000-0000-4000-8000-000000000000"
const MINUTE = 60_000

/** What each did, the latest first: a state and its minutes. */
type Machine = { name: string; past: [BoardStateKind, number][] }
const MACHINES: Machine[] = [
  { name: "Machine 01", past: [["running", 100], ["stopped", 20], ["running", 900]] },
  { name: "Machine 02", past: [["stopped", 10], ["running", 1000]] },
  { name: "Machine 03", past: [["running", 200], ["unknown", 60], ["running", 60], ["stopped", 700]] },
  { name: "Machine 04", past: [["unknown", 3000], ["running", 100]] },
  { name: "Machine 05", past: [["stopped", 300], ["running", 1000]] },
  { name: "Machine 06", past: [["running", 30], ["stopped", 40], ["running", 50], ["stopped", 100], ["running", 900]] },
  { name: "Machine 07", past: [["running", 1500], ["stopped", 100]] },
  { name: "Machine 08", past: [["stopped", 50], ["running", 1000]] },
  { name: "Machine 09", past: [["running", 5], ["stopped", 200], ["running", 1000]] },
]

function answer(query: BoardStatesQuery, on: boolean[]): BoardStates {
  const now = Date.now()
  const [from, to] = "period" in query ? [now - 900 * MINUTE, now + 540 * MINUTE] : [Date.parse(query.from), Date.parse(query.to)]
  const until = Math.min(now, to)
  const iso = (at: number) => new Date(at).toISOString()
  const series = query.series.map((one, at): BoardStates["series"][number] => {
    const machine = MACHINES.findIndex((_, index) => id(index) === one.device_uuid)
    const counts = (one.running?.[0] ?? true) as boolean
    let end = now
    const parts = MACHINES[machine].past.map(([state, minutes]) => {
      const part = { state, from: end - minutes * MINUTE, to: end, value: state === "unknown" ? null : state === "running" ? on[at] ?? counts : !(on[at] ?? counts) }
      end = part.from
      return part
    })
    const inside = parts.filter((part) => part.to > from).map((part) => ({ ...part, from: Math.max(from, part.from), to: Math.min(until, part.to) })).reverse()
    const spent = (state: BoardStateKind) => inside.filter((part) => part.state === state).reduce((sum, part) => sum + part.to - part.from, 0)
    const [running_ms, stopped_ms] = [spent("running"), spent("stopped")]
    const silent = parts[0].state === "unknown"
    return {
      device: { uuid: one.device_uuid, name: MACHINES[machine].name },
      parameter: { uuid: parameter, name: "Run signal", data_type: "boolean", states: [] },
      available: true,
      presence: silent ? "offline" : "online",
      state: parts[0].state,
      value: parts[0].value,
      since: silent ? null : iso(parts[0].from),
      since_exact: machine !== 6,
      last_reading_at: iso(silent ? parts[0].from : now),
      running_ms,
      stopped_ms,
      unknown_ms: spent("unknown"),
      running_percent: running_ms + stopped_ms ? (100 * running_ms) / (running_ms + stopped_ms) : null,
      timeline: inside.map((part) => ({ ...part, from: iso(part.from), to: iso(part.to) })),
      sampled: false,
    }
  })
  const of = (state: BoardStateKind) => series.filter((one) => one.state === state).length
  return { from: iso(from), to: iso(to), until: iso(until), live: true, timezone: "UTC", running: of("running"), reporting: series.length - of("unknown"), not_reporting: of("unknown"), series }
}

const panelOf = (config: Partial<DashboardWidget["config"]>, title = "Hall states") =>
  ({
    id: "states",
    type: "state_history",
    title,
    description: "",
    schema_version: 2,
    config: {
      sources: MACHINES.map((machine, index) => ({ device_uuid: id(index), parameter_uuid: parameter, device_name: machine.name, label: "Run signal", unit: null, data_type: "boolean", precision: null, color: "#2563eb", base: { label: "Normal", color: "#64748b" }, thresholds: [] })),
      ...config,
    },
  }) as DashboardWidget

async function setup(page: Page, widgets: DashboardWidget[], h = 20) {
  const dashboard = {
    uuid: "first",
    name: "Hall",
    widgets,
    layouts: { lg: widgets.map((one, at) => ({ i: one.id, x: 0, y: at * h, w: 12, h })) },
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
  const asked: BoardStatesQuery[] = []
  const errors: string[] = []
  const state = { failing: false }
  page.on("pageerror", (error) => errors.push(error.message))
  await page.route("**/up", (route) => route.fulfill({ body: "ok" }))
  await page.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname
    const json = (data: unknown) => route.fulfill({ json: data })
    if (path === "/api/v1/me")
      return json({ data: { id: 1, name: "Dashboard operator", email: "operator@example.test", email_verified_at: "2026-01-01", is_super_admin: false, capabilities: { platform_administration: false }, organizations: [{ uuid: org, name: "Acme Manufacturing", slug: "acme", capabilities: { devices: { manage: true, view: true } } }] } })
    if (path.endsWith("/measurements/states")) {
      if (state.failing) return route.fulfill({ status: 503, json: { message: "The readings are not available now." } })
      const query = route.request().postDataJSON() as BoardStatesQuery
      asked.push(query)
      return json({ data: answer(query, []) })
    }
    if (path.endsWith("/dashboards")) return json({ data: [dashboard] })
    if (path.includes("/dashboards/")) {
      if (route.request().method() === "PUT") {
        Object.assign(dashboard, route.request().postDataJSON(), { revision: dashboard.revision + 1 })
        saved.push(structuredClone(dashboard))
      }
      return json({ data: dashboard })
    }
    if (path.endsWith("/commands")) return json({ data: [] })
    if (path.endsWith("/devices")) return json({ data: MACHINES.map((one, index) => ({ uuid: id(index), name: one.name })), meta: { current_page: 1, last_page: 1, total: MACHINES.length } })
    const index = MACHINES.findIndex((_, at) => path.includes(`/devices/${id(at)}`))
    if (index < 0) return json({ data: [] })
    if (path.endsWith("/measurements/latest"))
      return json({ data: [{ parameter_uuid: parameter, key: "run", label: "Run signal", data_type: "boolean", unit: null, value: MACHINES[index].past[0][0] === "running", quality: "good", received_at: new Date().toISOString(), historical: false }], presence: "online" })
    if (path.endsWith("/state-history")) return json({ data: { from: new Date(0).toISOString(), to: new Date().toISOString(), durations: [], timeline: [], sampled: false } })
    return json({
      data: {
        uuid: id(index),
        name: MACHINES[index].name,
        presence: "online",
        applied_configuration_uuid: "c",
        last_applied_configuration_uuid: "c",
        configurations: [{ uuid: "c", revision: 1, definition: { mappings: [], profile_canonical_json: JSON.stringify({ parameters: [{ uuid: parameter, key: "run", label: "Run signal", data_type: "boolean", unit: null, kind: "measurement" }] }) } }],
        retention: { days: 90, source: "platform" },
        reporting_timezone: "UTC",
      },
    })
  })
  return { saved, asked, errors, state }
}

const settled = (page: Page) =>
  page.evaluate(() => Promise.all(document.getAnimations().filter((one) => one.effect?.getComputedTiming().iterations !== Infinity).map((one) => one.finished.catch(() => null))).then(() => undefined))
const violations = async (page: Page) => {
  await settled(page)
  const audit = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa"]).analyze()
  return audit.violations.map((one) => ({ id: one.id, nodes: one.nodes.map((node) => node.target) }))
}
const names = (page: Page) => page.locator("li[data-state]").evaluateAll((rows) => rows.map((row) => row.textContent!.match(/Machine \d\d/)![0]))
const theme = (page: Page, scheme: string) => page.addInitScript((value) => localStorage.setItem("theme", value), scheme)

for (const scheme of ["light", "dark"] as const)
  test(`a board puts what is not running first (${scheme})`, async ({ page }, info) => {
    await theme(page, scheme)
    const { asked, errors } = await setup(page, [panelOf({ layout: "board", period: "today" })])
    await page.goto(`${basePath}/first`)
    const board = page.locator('[data-slot="state-board"]')
    await expect(board).toContainText("5 of 8 running")
    await expect(board).toContainText("1 not reporting")
    await expect(board.getByRole("heading")).toHaveText(["Idle, longest first", "Running, longest first", "Not reporting"])
    expect(await names(page)).toEqual(["Machine 05", "Machine 08", "Machine 02", "Machine 07", "Machine 03", "Machine 01", "Machine 06", "Machine 09", "Machine 04"])
    await expect(board.locator("li").first()).toContainText(/Idle\s*5 h 00/)
    await expect(board.locator("li", { hasText: "Machine 07" })).toContainText(/Running\s*over 25 h 00/)
    await expect(board.locator("li", { hasText: "Machine 04" })).toContainText("No data")
    await expect(board).toContainText("The percentage is of the time with data.")
    // One request for all nine.
    expect(asked).toHaveLength(1)
    expect(asked[0]).toMatchObject({ period: "today" })
    expect(asked[0].series).toHaveLength(9)
    // A new board of nine is tall enough for all of it.
    const body = page.locator('[data-slot="widget-body"]')
    expect(await body.evaluate((one) => one.scrollHeight - one.clientHeight)).toBeLessThanOrEqual(0)
    await settled(page)
    await page.screenshot({ path: info.outputPath(`board-${scheme}.png`) })
    expect(await violations(page)).toEqual([])
    expect(errors).toEqual([])
  })

test("on a phone the strips stand under the names", async ({ page }, info) => {
  await page.setViewportSize({ width: 390, height: 1100 })
  const { errors } = await setup(page, [panelOf({ layout: "board" })])
  await page.goto(`${basePath}/first`)
  const row = page.locator("li[data-state]").first()
  await expect(row).toContainText("Machine 05")
  const [name, strip] = await Promise.all([row.getByText("Machine 05", { exact: true }).boundingBox(), row.locator('[data-slot="state-strip"]').boundingBox()])
  expect(strip!.y).toBeGreaterThan(name!.y + name!.height - 1)
  expect(strip!.width).toBeGreaterThan(300)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)
  const body = page.locator('[data-slot="widget-body"]')
  expect(await body.evaluate((one) => one.scrollHeight - one.clientHeight)).toBeLessThanOrEqual(0)
  await settled(page)
  await page.screenshot({ path: info.outputPath("board-phone.png") })
  expect(await violations(page)).toEqual([])
  expect(errors).toEqual([])
})

for (const [scheme, size] of [["dark", undefined], ["light", "large"]] as const)
  test(`a wall fills a TV without scrolling, in fixed places (${scheme}, ${size ?? "normal"})`, async ({ page }, info) => {
    await theme(page, scheme)
    await page.setViewportSize({ width: 1920, height: 1080 })
    const { asked, errors } = await setup(page, [panelOf({ layout: "wall", ...(size ? { text_size: size } : {}) })])
    await page.goto(`${basePath}/first?kiosk=1`)
    const wall = page.locator('[data-slot="state-wall"]')
    await expect(wall).toContainText("Hall states")
    await expect(wall).toContainText("5 of 8 running")
    expect(await names(page)).toEqual(MACHINES.map((one) => one.name))
    const kiosk = page.locator("[data-kiosk]")
    expect(await kiosk.evaluate((one) => [one.scrollHeight - one.clientHeight, one.scrollWidth - one.clientWidth])).toEqual([0, 0])
    const box = (await wall.boundingBox())!
    expect(box.y + box.height).toBeLessThanOrEqual(1080)
    // No text under 36 pixels, and nothing cut off.
    const texts = await wall.evaluate((root) => {
      const found: { text: string; size: number; cut: boolean }[] = []
      const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
      for (let node = walker.nextNode(); node; node = walker.nextNode()) {
        const parent = node.parentElement!
        if (!node.textContent!.trim() || parent.closest(".sr-only")) continue
        const line = parent.closest<HTMLElement>(".truncate")
        found.push({ text: node.textContent!, size: parseFloat(getComputedStyle(parent).fontSize), cut: Boolean(line && line.scrollWidth > line.clientWidth + 1) })
      }
      return found
    })
    expect(texts.filter((one) => one.size < 36)).toEqual([])
    expect(texts.filter((one) => one.cut)).toEqual([])
    // A wall is about now: it reads an hour, whatever the dashboard's period.
    expect(asked).toHaveLength(1)
    expect(asked[0]).toHaveProperty("from")
    await settled(page)
    await page.screenshot({ path: info.outputPath(`wall-${scheme}.png`) })
    expect(await violations(page)).toEqual([])
    expect(errors).toEqual([])
  })

for (const [layout, scheme] of [["wall", "dark"], ["wall", "light"], ["board", "dark"], ["board", "light"]] as const)
  test(`a label of one's own is the name on a ${layout}, whatever the device is called (${scheme})`, async ({ page }, info) => {
    await theme(page, scheme)
    if (layout === "wall") await page.setViewportSize({ width: 1920, height: 1080 })
    const long = "Building 7 packing hall machine 01 drive cabinet"
    const panel = panelOf({ layout })
    // The first has a short label; the next two have one label between them.
    panel.config.sources = panel.config.sources.map((source, index) => ({ ...source, label: ["Packer", "Twin", "Twin"][index] ?? source.label }))
    const was = MACHINES[0].name
    MACHINES[0].name = long
    try {
      const { errors } = await setup(page, [panel])
      await page.goto(`${basePath}/first${layout === "wall" ? "?kiosk=1" : ""}`)
      const row = page.locator("li[data-state]", { hasText: "Packer" })
      await expect(row).toContainText(`Packer (${long} · Run signal)`)
      const name = row.getByTitle(`Packer (${long} · Run signal)`)
      expect(await name.evaluate((one) => one.scrollWidth <= one.clientWidth + 1)).toBe(true)
      await expect(page.locator("li[data-state]", { hasText: "Machine 02" })).toHaveCount(1)
      await expect(page.locator("li[data-state]", { hasText: "Twin" })).toHaveCount(0)
      await settled(page)
      await page.screenshot({ path: info.outputPath(`names-${layout}-${scheme}.png`) })
      expect(await violations(page)).toEqual([])
      expect(errors).toEqual([])
    } finally {
      MACHINES[0].name = was
    }
  })

test("a wall on a phone scrolls, and says when it stops updating", async ({ page }, info) => {
  await page.setViewportSize({ width: 390, height: 900 })
  const { state } = await setup(page, [panelOf({ layout: "wall" })])
  await page.goto(`${basePath}/first`)
  const wall = page.locator('[data-slot="state-wall"]')
  await expect(wall).toContainText("Machine 09")
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)
  await settled(page)
  await page.screenshot({ path: info.outputPath("wall-phone.png") })
  // The answers stop: the panel says so, and its times stand still.
  await page.setViewportSize({ width: 1440, height: 900 })
  state.failing = true
  await page.getByRole("button", { name: /Last 6 hours/ }).click()
  await page.getByRole("button", { name: /^Refresh/ }).first().click()
  await expect(wall).toContainText("Not updating since", { timeout: 15000 })
})

test("several on/off readings are offered a board first, and the editor sets what counts as running", async ({ page }, info) => {
  const { saved, errors } = await setup(page, [panelOf({ layout: "board" })])
  await page.goto(`${basePath}/first`)
  await page.getByRole("button", { name: "Edit dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Add panel below", exact: true }).click()
  const dialog = page.getByRole("dialog", { name: "Add panel" })
  for (const name of ["Machine 01", "Machine 02"]) {
    await dialog.getByRole("button", { name, exact: true }).click()
    await dialog.getByRole("checkbox", { name: /Run signal/ }).last().click()
  }
  await expect(dialog.getByRole("article").first()).toHaveAccessibleName("State board suggestion")
  await settled(page)
  await page.screenshot({ path: info.outputPath("picker.png") })
  await dialog.getByRole("article").first().getByRole("button", { name: "Customize", exact: true }).click()

  await expect(page.getByRole("radio", { name: "Board", exact: true })).toBeChecked()
  await page.getByRole("radio", { name: "Off is running", exact: true }).click()
  await page.getByRole("textbox", { name: "Name of Off" }).fill("Open")
  await page.getByRole("textbox", { name: "Name of On" }).fill("Shut")
  await page.getByRole("textbox", { name: "Display label" }).fill("Side door")
  await expect(page.locator('[data-slot="state-board"]')).toContainText("Side door")
  await page.getByRole("button", { name: "Use for the other reading with these states" }).click()
  await page.getByRole("radio", { name: "Fixed", exact: true }).click()
  await expect(page.locator('[data-slot="state-board"]')).toContainText("1 of 2 open")
  await settled(page)
  await page.screenshot({ path: info.outputPath("editor.png"), fullPage: true })
  expect(await violations(page)).toEqual([])
  await page.getByRole("button", { name: "Apply to dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Save dashboard", exact: true }).click()
  await expect.poll(() => saved.length).toBe(1)
  const added = saved[0].widgets.at(-1)!
  expect(added.config).toMatchObject({ layout: "board", order: "fixed" })
  for (const source of added.config.sources) expect(source).toMatchObject({ running_values: [false], state_labels: [{ value: false, label: "Open" }, { value: true, label: "Shut" }] })
  expect(saved[0].layouts.lg?.at(-1)).toMatchObject({ w: 12 })
  expect(errors).toEqual([])
})
