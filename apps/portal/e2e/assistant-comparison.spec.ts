import { readFileSync } from "node:fs"
import { test, expect, type Page } from "@playwright/test"
import AxeBuilder from "@axe-core/playwright"
import { mockAssistant, mockRun, openConversation, type MockConversation } from "./assistant-mock"

// Charts and comparisons below a reply (spec 045 US4, FR-020 to FR-028).
const org = "08b842d4-dbe9-44b7-a82f-8409bf31401a"
const base = `/organizations/${org}`
const pump = (n: number) => `1111111${n}-1111-4111-8111-111111111111`
const power = "22222222-2222-4222-8222-222222222221"
const heat = "22222222-2222-4222-8222-222222222222"
const energy = "22222222-2222-4222-8222-222222222223"
const hour = 3600000
const day = 24 * hour
const end = Math.floor(Date.now() / day) * day
const week = { from: new Date(end - 7 * day).toISOString(), to: new Date(end).toISOString() }

const source = (n: number, parameter: string, more: object = {}) => ({
  device_uuid: pump(n), device_name: `Pump ${n}`, parameter_uuid: parameter, label: "Power", unit: "kW", data_type: "number", precision: null,
  color: ["#0a6b63", "#3a83cc"][n - 1], base: { label: "Current", color: "#64748b" }, thresholds: [], ...more,
})
const panelView = (id: string, title: string, type: string, sources: object[], more: object = {}) => ({
  id, run_id: "r-1", kind: "panel", title, period: week, created_at: new Date().toISOString(),
  definition: { id: `p-${id}`, schema_version: 2, type, title, description: "", config: { sources, ...(type === "consumption" && { bucket: "1d" }) } },
  ...more,
})
const tableView = (id: string, title: string, definition: object = {}) => ({
  id, run_id: "r-1", kind: "comparison", title, period: week, created_at: new Date().toISOString(),
  definition: {
    series: [1, 2].map((n) => ({ device_uuid: pump(n), device_name: `Pump ${n}`, parameter_uuid: power, label: "Power" })),
    limit: 8, limit_assumed: true, bucket: null, ...definition,
  },
})

type Asked = { series: { device_uuid: string; from: string; to: string }[]; limit?: number; bucket?: string }

/** Figures that depend on what was asked, so a test can see them read again. */
function compared(asked: Asked) {
  const { limit = null, bucket = null } = asked
  const series = asked.series.map((one, index) => ({
    device: { uuid: one.device_uuid, name: `Pump ${one.device_uuid[7]}` }, parameter: { uuid: power, name: "Power" },
    from: one.from, to: one.to, timezone: "UTC", covered_percent: index ? 71.2 : 100, last_reading_at: one.to,
    ...(bucket && { buckets: [] }),
  }))
  const pair = (key: string, unit: string | null, values: number[], more: object = {}) => ({
    key, unit, values, difference: values[1] - values[0], difference_percent: 34, ...more,
  })
  return {
    kind: bucket ? "counter" : "number", unit: bucket ? "kWh" : "kW", limit, bucket, series,
    figures: bucket
      ? [pair("total", "kWh", [120, 160]), pair("highest_bucket", "kWh", [20, 30])]
      : [
          pair("average", "kW", [6, 8]),
          ...(limit === null ? [] : [pair("time_above", "s", [limit * hour / 1000, 9 * hour / 1000], { texts: [`${limit} h`, "9 h"], difference_text: `${9 - limit} h` })]),
        ],
    notes: [{ code: "low_coverage", series: 1, message: "Pump 2's Power has readings for 71.2% of its period." }],
  }
}

async function setup(page: Page) {
  const errors: string[] = []
  page.on("pageerror", (error) => errors.push(error.message))
  page.on("console", (message) => {
    if (message.type() === "error" && !message.text().includes("Failed to load resource")) errors.push(message.text())
  })
  const context = {
    uuid: org, name: "Acme", slug: "acme",
    capabilities: { devices: { view: true, manage: true }, dashboards: { view: true, create: true, manage: true }, features: {} },
  }
  const asked: Asked[] = []
  const history: { device: string; from: string; to: string }[] = []
  await page.route("**/api/**", async (route) => {
    const url = new URL(route.request().url())
    const path = url.pathname
    const json = (value: unknown) => route.fulfill({ contentType: "application/json", body: JSON.stringify(value) })
    if (path === "/api/v1/me")
      return json({
        data: {
          id: 1, name: "Operator", email: "operator@example.test", email_verified_at: "2026-01-01",
          capabilities: { platform_administration: false }, organizations: [context],
        },
      })
    if (path.endsWith("/context")) return json({ data: context })
    if (path.endsWith("/overview"))
      return json({
        data: {
          generated_at: new Date().toISOString(), devices: { total: 2, online: 2, offline: 0, stale: 0, unknown: 0 },
          alerts: { active: 0, unacknowledged: 0, latest_active: [] }, automations: { active: 0, failed: 0, suspended: 0 }, discovery: { pending: 0 },
        },
      })
    if (path.endsWith("/measurements/comparison")) {
      asked.push(route.request().postDataJSON())
      return json({ data: compared(asked.at(-1)!) })
    }
    const query = Object.fromEntries(url.searchParams) as { from: string; to: string; parameter_uuid: string; bucket: string }
    const device = path.match(/\/devices\/([0-9a-f-]{36})/)?.[1] ?? ""
    const from = Date.parse(query.from), to = Date.parse(query.to)
    if (path.endsWith("/measurements/increase"))
      return json({
        data: {
          ...query, timezone: "UTC", unit: "kWh",
          points: [0, 1, 2, 3, 4, 5, 6].map((n) => ({ at: new Date(from + n * day).toISOString(), increase: 15 + n, samples: 24, resets: 0, partial: false })),
        },
      })
    if (path.endsWith("/measurements/history")) {
      history.push({ device, from: query.from, to: query.to })
      const step = (to - from) / 100
      const points = Array.from({ length: 100 }, (_, n) => ({
        at: new Date(from + n * step).toISOString(), value: (device === pump(2) ? 8 : 6) + Math.sin(n / 5), min: 5, max: 9, count: 1,
      })).filter((_, n) => device === pump(1) || n < 40 || n > 68)
      // Where the second pump stopped reporting, the line breaks.
      if (device === pump(2)) points.splice(40, 0, { at: new Date(from + 40 * step).toISOString(), value: null as unknown as number, min: 0, max: 0, count: 0 })
      return json({ data: [{ configuration_uuid: "c", unit: query.parameter_uuid === heat ? "°C" : "kW", data_type: "number", points }] })
    }
    if (/\/devices\/[0-9a-f-]{36}$/.test(path))
      return json({
        data: {
          uuid: device, code: "pump", name: `Pump ${device[7]}`, lifecycle: "active", presence: "online", last_seen_at: week.to,
          retention: { days: 400, source: "platform", cutoff: null }, reporting_timezone: "UTC", configurations: [], tags: [],
        },
      })
    return json({ data: [], meta: { total: 0, current_page: 1, last_page: 1 } })
  })
  return { errors, asked, history }
}

/** A conversation about the two pumps, open in the panel beside the devices or as a whole page. */
async function ask(page: Page, views: object[], run = mockRun("r-1", "Compare the two pumps", "Pump 2 draws more power."), whole = false) {
  const state = await setup(page)
  const conversation: MockConversation = { id: "c-1", title: "The two pumps", runs: [run], detail: () => ({ views }) }
  await mockAssistant(page, { conversations: [conversation], readings: { enabled: true, may_change: false } })
  await page.goto(`${base}/${whole ? "assistant/c-1" : "devices"}`)
  const panel = whole ? page.getByRole("main") : await openConversation(page, "The two pumps")
  return { ...state, panel, run }
}
const card = (page: Page, name: string) => page.getByRole("region", { name, exact: true })
const settled = (page: Page) =>
  page.evaluate(() => Promise.all(document.getAnimations().map((one) => one.finished.catch(() => null)))).catch(() => null)

const both = [panelView("1", "Power of both pumps", "timeseries", [source(1, power), source(2, power)]), tableView("2", "Power of both pumps")]

test("a chart shows before the answer, in one card with its table", async ({ page }) => {
  const { errors, panel, run } = await ask(page, both, mockRun("r-1", "Compare the two pumps", null))
  const chart = card(page, "Power of both pumps")
  await expect(chart.getByRole("img", { name: /Power of both pumps/ })).toBeVisible()
  await expect(panel.getByText("Pump 2 draws more power.")).toHaveCount(0)
  await expect(chart).toHaveCount(1)
  const table = chart.getByRole("table")
  await expect(table.getByRole("columnheader")).toHaveText(["Figure", "Pump 1", "Pump 2", "Difference"])
  await expect(table.getByRole("row", { name: /Average of readings/ })).toContainText("+2 kW")
  // The gap: how much of the period has readings, and what to know of it.
  await expect(table.getByRole("row", { name: /Period with readings/ })).toContainText("71.2%")
  await expect(chart.getByText("Pump 2's Power has readings for 71.2% of its period.")).toBeVisible()

  Object.assign(run, { status: "completed", answer: "Pump 2 draws more power." })
  await expect(panel.getByText("Pump 2 draws more power.")).toBeVisible()
  await expect(chart.getByRole("img", { name: /Power of both pumps/ })).toBeVisible()
  expect(errors).toEqual([])
})

test("another period reads the chart and the table again, and says what the answer was about", async ({ page }) => {
  const { asked, history } = await ask(page, both)
  const chart = card(page, "Power of both pumps")
  await expect(chart.getByRole("table")).toBeVisible()
  expect(asked[0].series.map((one) => one.from)).toEqual([week.from, week.from])
  await chart.getByRole("button", { name: /Time range/ }).click()
  await page.getByRole("radio", { name: "Last 24 hours" }).click()
  await page.keyboard.press("Escape")
  await expect(chart.getByText(/The answer above is about/)).toBeVisible()
  await expect.poll(() => asked.at(-1)!.series.map((one) => Date.parse(one.to) - Date.parse(one.from))).toEqual([day, day])
  await expect.poll(() => new Set(history.map((one) => Date.parse(one.to) - Date.parse(one.from)))).toEqual(new Set([7 * day, day]))
  await chart.getByRole("button", { name: "Show that again" }).click()
  await expect(chart.getByText(/The answer above is about/)).toHaveCount(0)
})

test("a limit the assistant chose is said to be its own, and can be changed", async ({ page }) => {
  const { asked } = await ask(page, both)
  const chart = card(page, "Power of both pumps")
  await expect(chart.getByRole("rowheader", { name: "Time at or above 8 kW" })).toBeVisible()
  await expect(chart.getByText("The assistant chose this limit.")).toBeVisible()
  await chart.getByRole("spinbutton", { name: "Limit (kW)" }).fill("5")
  await page.keyboard.press("Enter")
  await expect(chart.getByRole("rowheader", { name: "Time at or above 5 kW" })).toBeVisible()
  expect(asked.at(-1)!.limit).toBe(5)
  await expect(chart.getByText("The assistant chose this limit.")).toHaveCount(0)
  await expect(chart.getByText("The answer above is about a limit of 8 kW.")).toBeVisible()
  await chart.getByRole("spinbutton", { name: "Limit (kW)" }).fill("")
  await chart.getByRole("button", { name: "Apply" }).click()
  await expect(chart.getByRole("rowheader", { name: /Time at or above/ })).toHaveCount(0)
  expect(asked.at(-1)).not.toHaveProperty("limit")
})

test("a counter is compared as usage, in the detail the person picks", async ({ page }) => {
  const energies = [1, 2].map((n) => source(n, energy, { label: "Energy", unit: "kWh" }))
  const { asked } = await ask(page, [
    panelView("1", "Energy of both pumps", "consumption", energies),
    tableView("2", "Energy of both pumps", { limit: null, limit_assumed: false, bucket: "1d" }),
  ])
  const chart = card(page, "Energy of both pumps")
  await expect(chart.getByRole("rowheader", { name: "Highest day" })).toBeVisible()
  await expect(chart.getByRole("spinbutton")).toHaveCount(0)
  await chart.getByRole("combobox", { name: "Detail of Energy of both pumps" }).click()
  await page.getByRole("option", { name: "Each week" }).click()
  await expect(chart.getByRole("rowheader", { name: "Highest week" })).toBeVisible()
  expect(asked.at(-1)!.bucket).toBe("1w")
  await expect(chart.getByText("The answer above is about each day.")).toBeVisible()
})

test("readings of two units keep a chart each", async ({ page }) => {
  await ask(page, [
    panelView("1", "Power of pump 1", "timeseries", [source(1, power)]),
    panelView("2", "Temperature of pump 1", "timeseries", [source(1, heat, { label: "Temperature", unit: "°C" })]),
  ])
  await expect(card(page, "Power of pump 1").getByRole("img", { name: /kW over time/ })).toBeVisible()
  await expect(card(page, "Temperature of pump 1").getByRole("img", { name: /°C over time/ })).toBeVisible()
})

test("the readings and the table can be downloaded, and opened in measurement history", async ({ page }) => {
  await ask(page, both)
  const chart = card(page, "Power of both pumps")
  await expect(chart.getByRole("img", { name: /Power of both pumps/ })).toBeVisible()
  await expect(chart.getByRole("table")).toBeVisible()
  const saved = async (item: string) => {
    // By keyboard alone.
    await chart.getByRole("button", { name: "Actions for Power of both pumps" }).focus()
    await page.keyboard.press("Enter")
    const download = page.waitForEvent("download")
    await page.getByRole("menuitem", { name: item }).focus()
    await page.keyboard.press("Enter")
    const file = await download
    return { name: file.suggestedFilename(), text: readFileSync(await file.path(), "utf8") }
  }
  const readings = await saved("Download readings (CSV)")
  expect(readings.name).toBe("power-of-both-pumps.csv")
  expect(readings.text).toContain("time,device,parameter,average,unit,min,max,samples")
  expect(readings.text).toContain("Pump 2,Power,")
  const table = await saved("Download table (CSV)")
  expect(table.text).toContain("figure,unit,Pump 1,Pump 2,difference,difference_percent")
  expect(table.text).toContain("Time at or above 8 kW,s,28800,32400,3600,34")

  await chart.getByRole("button", { name: "Actions for Power of both pumps" }).click()
  await page.getByRole("menuitem", { name: "Pump 2 · Power" }).click()
  await expect(page).toHaveURL(new RegExp(`/devices/${pump(2)}/history\\?parameter=${power}&from=`))
  expect(new URL(page.url()).searchParams.get("to")).toBe(week.to)
})

test("an old conversation keeps the place of a chart the person may no longer open", async ({ page }) => {
  const { errors, asked } = await ask(page, [panelView("1", "Power of both pumps", "timeseries", [], { definition: null })])
  await expect(card(page, "Power of both pumps")).toContainText("a device it uses is gone, or you can’t open it now")
  expect(asked).toEqual([])
  expect(errors).toEqual([])
})

test("a figure nothing confirms is named below the answer", async ({ page }) => {
  const { panel } = await ask(page, [], mockRun("r-1", "Compare the two pumps", "Pump 2 draws 9.9 kW.", { unconfirmed: ["9.9 kW"] }))
  await expect(panel.getByRole("note")).toHaveText("Not found in the stored readings: 9.9 kW. Check it before relying on it.")
})

for (const viewport of [{ width: 1440, height: 1000 }, { width: 390, height: 844 }])
  test(`charts and tables read well to assistive technology at ${viewport.width} px`, async ({ page }) => {
    await page.setViewportSize(viewport)
    await ask(page, both, undefined, true)
    const chart = card(page, "Power of both pumps")
    await expect(chart.getByRole("table")).toBeVisible()
    await expect(chart.getByRole("img", { name: /Power of both pumps/ })).toBeVisible()
    await settled(page)
    expect((await new AxeBuilder({ page }).include('[data-slot="widget-card"]').analyze()).violations).toEqual([])
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  })
