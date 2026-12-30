import { readFileSync } from "node:fs"
import { test, expect, type Page } from "@playwright/test"
import AxeBuilder from "@axe-core/playwright"
import { mockAssistant, mockRun, openConversation, type MockConversation } from "./assistant-mock"

// Figures by place below a reply, and places in the "@" list (spec 046 US8, FR-052 and FR-056).
const org = "08b842d4-dbe9-44b7-a82f-8409bf31401a"
const base = `/organizations/${org}`
const id = (n: number) => `4444444${n}-4444-4444-8444-444444444444`
const plant = id(0)
const energy = "22222222-2222-4222-8222-222222222223"
const november = { from: "2026-11-01T00:00:00Z", to: "2026-12-01T00:00:00Z" }
const october = { from: "2026-10-01T00:00:00Z", to: "2026-11-01T00:00:00Z" }

const view = (more: object = {}, title = "Energy of each line") => ({
  id: "1", run_id: "r-1", kind: "groups", title, period: november, created_at: new Date().toISOString(),
  definition: {
    within: [{ entity_uuid: plant }], by: "places", level: null, figure: "total", readings: [energy], limit: null, limit_assumed: false,
    count_together: [], compared: null, timed: true, draw: "bars", ...more,
  },
})

type Asked = { by: string; opened?: { entity_uuid: string }; from?: string; compared_from?: string; figure: string }

function figures(asked: Asked) {
  const values = asked.opened ? [900, 600] : [1500, 900, 600]
  const total = values.reduce((sum, one) => sum + one, 0)
  const row = (value: number) => ({
    devices: 2, value, share_percent: Math.round((value / total) * 1000) / 10, covered_percent: 98.5,
    ...(asked.compared_from && { compared: value - 100, difference: 100, difference_percent: 7.1, difference_in_words: "more" }),
  })
  return {
    figure: asked.figure, unit: "kWh", readings: ["Active energy"], ...november, timezone: "UTC",
    groups: values.map((value, n) => ({
      ...(asked.opened ? { device: { uuid: id(n + 5), name: `Meter ${n + 1}` } } : { place: { uuid: id(n + 1), name: `Line ${n + 1}`, path: `Riverside/Line${n + 1}` } }),
      ...row(value),
    })),
    together: { ...row(total), share_percent: undefined, devices: asked.opened ? 2 : 6 },
    above_others: asked.opened ? undefined : [{ devices: [{ uuid: id(9), name: "Main meter" }], place: "Riverside", value: 3100, measured_below: 3000, meters_below: 6, difference: 100 }],
    not_in_it: asked.opened ? [] : [{ why: "no_readings", devices: 1, names: ["Meter 7"] }],
    notes: [],
  }
}

const settled = (page: Page) =>
  page.evaluate(() => Promise.all(document.getAnimations().map((one) => one.finished.catch(() => null)))).catch(() => null)
const wrong = async (page: Page, within: string) => {
  await settled(page)
  return (await new AxeBuilder({ page }).include(within).analyze()).violations.map((one) => `${one.id}: ${one.nodes[0]?.html}`)
}

/** A conversation with these groups below its reply. `refuse` answers the figures with a status. */
async function ask(page: Page, views: object[], { refuse = () => 0, whole = false }: { refuse?: () => number; whole?: boolean } = {}) {
  const errors: string[] = []
  page.on("pageerror", (error) => errors.push(error.message))
  page.on("console", (message) => {
    if (message.type() === "error" && !message.text().includes("Failed to load resource")) errors.push(message.text())
  })
  const context = {
    uuid: org, name: "Acme", slug: "acme",
    capabilities: { devices: { view: true, manage: true }, dashboards: { view: true }, entities: { view: true }, features: {} },
  }
  const asked: Asked[] = []
  const place = (n: number, name: string, path: string) => ({
    uuid: id(n), name, path, path_name: name.replace(" ", ""), depth: path.split("/").length, parent_uuid: null, icon: null, color: null, children_count: 0, archived_at: null,
    type: { uuid: "t", key: "line", name: "Line", icon: "factory", color: "#0a6b63" },
  })
  await page.route("**/api/**", async (route) => {
    const url = new URL(route.request().url())
    const path = url.pathname
    const json = (value: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(value) })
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
    if (path.endsWith("/measurements/groups")) {
      const status = refuse()
      if (status) return json({ message: "This is not open to you." }, status)
      asked.push(route.request().postDataJSON())
      return json({ data: figures(asked.at(-1)!) })
    }
    if (path.endsWith("/entities/search") || path.endsWith("/entities")) {
      const found = [place(1, "Line 1", "Riverside/Line1"), place(4, "Line 1", "Hillside/Line1"), place(0, "Riverside", "Riverside")]
      const words = (url.searchParams.get("q") ?? url.searchParams.get("search") ?? "").toLowerCase()
      const data = found.filter(({ name }) => name.toLowerCase().includes(words))
      return json({ data, meta: { total: data.length, current_page: 1, last_page: 1 } })
    }
    return json({ data: [], meta: { total: 0, current_page: 1, last_page: 1 } })
  })
  const conversation: MockConversation = {
    id: "c-1", title: "Energy of the lines", runs: [mockRun("r-1", "What did each line use?", "Line 1 used half of it.")], detail: () => ({ views }),
  }
  const { requests } = await mockAssistant(page, {
    conversations: [conversation], readings: { enabled: true, may_change: false },
    onMessage: (_, body) => mockRun("r-2", body.text, "Line 1 of Hillside."),
  })
  await page.goto(`${base}/${whole ? "assistant/c-1" : "devices"}`)
  const panel = whole ? page.getByRole("main") : await openConversation(page, "Energy of the lines")
  return { errors, asked, panel, requests }
}
const card = (page: Page, name = "Energy of each line") => page.getByRole("region", { name, exact: true })

test("groups are bars, a doughnut and a table, and open to their devices", async ({ page }) => {
  const { errors, asked } = await ask(page, [view()])
  const shown = card(page)
  const lines = shown.getByRole("list", { name: "Energy of each line" })
  await expect(lines.getByRole("button")).toHaveText(["Line 1", "Line 2", "Line 3"])
  await expect(lines).toContainText("1,500 kWh")
  await expect(shown).toContainText("Total · Active energy")
  await expect(shown).toContainText("1 to 30 Nov 2026")
  await expect(shown).toContainText("Together3,000 kWh")
  // What is not in the sum is said.
  await expect(shown).toContainText("Not added: Main meter, 3,100 kWh. It measures what 6 others below it do, 3,000 kWh together.")
  await expect(shown).toContainText("No readings in the period: Meter 7.")
  expect(asked[0]).toEqual({ within: [{ entity_uuid: plant }], by: "places", figure: "total", readings: [energy], ...november })
  expect(await wrong(page, '[data-slot="widget-card"]')).toEqual([])

  // A group is read when it opens.
  expect(asked).toHaveLength(1)
  await lines.getByRole("button", { name: "Line 1" }).click()
  const behind = shown.getByRole("list", { name: "Devices of Line 1" })
  await expect(behind).toContainText("Meter 1900 kWh")
  expect(asked.at(-1)).toMatchObject({ by: "places", opened: { entity_uuid: id(1) } })
  await lines.getByRole("button", { name: "Line 1" }).click()
  await expect(behind).toHaveCount(0)

  // The percentages can be read without pointing at the doughnut.
  await shown.getByRole("radio", { name: "Doughnut" }).click()
  await expect(shown.getByRole("img", { name: "Energy of each line: Line 1 50%, Line 2 30%, Line 3 20%" })).toBeVisible()
  await expect(lines).toContainText("50% · 1,500 kWh")
  expect(await wrong(page, '[data-slot="widget-card"]')).toEqual([])

  await shown.getByRole("radio", { name: "Table" }).click()
  const table = shown.getByRole("table")
  await expect(table.getByRole("columnheader")).toHaveText(["Group", "Devices", "Figure", "Share", "Period with readings"])
  await expect(table.getByRole("row", { name: /^Line 2/ })).toHaveText("Line 22900 kWh30%98.5%")
  await table.getByRole("button", { name: "Line 2" }).click()
  await expect(table.getByRole("list", { name: "Devices of Line 2" })).toContainText("Meter 2600 kWh")
  expect(await wrong(page, '[data-slot="widget-card"]')).toEqual([])

  // The table as a file.
  await shown.getByRole("button", { name: "Actions for Energy of each line" }).click()
  const [file] = await Promise.all([page.waitForEvent("download"), page.getByRole("menuitem", { name: "Download table (CSV)" }).click()])
  expect(readFileSync((await file.path())!, "utf8")).toContain("Line 1,Riverside/Line1,2,1500,kWh,50")
  expect(errors).toEqual([])
})

test("the period before is beside each group", async ({ page }) => {
  const { asked } = await ask(page, [view({ compared: october, draw: "table" })])
  const table = card(page).getByRole("table")
  await expect(table.getByRole("row", { name: /^Line 1/ })).toContainText("1,400 kWh+100 kWh (+7.1%)")
  expect(asked[0]).toMatchObject({ compared_from: october.from, compared_to: october.to })
  await card(page).getByRole("radio", { name: "Bars" }).click()
  await expect(card(page).getByRole("list", { name: "Energy of each line" })).toContainText("+100 kWh (+7.1%)")
  expect(await wrong(page, '[data-slot="widget-card"]')).toEqual([])
})

test("a person who may not see the devices is told, and sees no figure", async ({ page }) => {
  let status = 403
  const { asked } = await ask(page, [view(), { ...view({}, "Energy of the halls"), id: "2", definition: null }], { refuse: () => status })
  // The API keeps back what a place that is gone, or not theirs, was asked for.
  await expect(card(page, "Energy of the halls")).toContainText("a place or device it uses is gone, or you can’t open it now")
  await expect(card(page).getByRole("alert")).toBeVisible()
  await expect(card(page)).not.toContainText("kWh")
  expect(asked).toHaveLength(0)
  status = 0
  await card(page).getByRole("button", { name: "Try again" }).click()
  await expect(card(page)).toContainText("1,500 kWh")
})

test("two places of one name are told apart in the @ list", async ({ page }) => {
  const { errors, panel, requests } = await ask(page, [])
  const box = panel.getByLabel("Message the assistant")
  await box.pressSequentially("What did @line 1")
  const places = page.getByRole("listbox", { name: "What to name in the message" }).getByRole("group", { name: "Places" })
  await expect(places.getByRole("option")).toHaveText(["Line 1Riverside", "Line 1Hillside"])
  expect(await wrong(page, '[data-slot="popover-content"]')).toEqual([])
  await places.getByRole("option", { name: "Line 1 Hillside" }).click()
  await box.pressSequentially("use?")
  await box.press("Enter")
  await expect(panel).toContainText("Line 1 of Hillside.")
  expect(requests.find((one) => one.path.endsWith("/messages"))!.body.page_context.mentions).toEqual([{ kind: "entity", uuid: id(4) }])
  expect(errors).toEqual([])
})

test("groups fit a phone", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await ask(page, [view({ compared: october, draw: "doughnut" })], { whole: true })
  await expect(card(page).getByRole("img", { name: /Line 1 50%/ })).toBeVisible()
  const wide = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)
  expect(wide).toBe(0)
  expect(await wrong(page, '[data-slot="widget-card"]')).toEqual([])
})
