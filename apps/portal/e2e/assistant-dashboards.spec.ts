import { test, expect, type Page } from "@playwright/test"
import AxeBuilder from "@axe-core/playwright"
import type { Dashboard, DashboardWidget } from "@iot-os/api-client"
import { mockAssistant, mockRun, openConversation, type MockConversation } from "./assistant-mock"

// Dashboards drafted in the conversation and saved by the person (spec 045 US5, FR-029 to FR-034).
const org = "08b842d4-dbe9-44b7-a82f-8409bf31401a"
const base = `/organizations/${org}`
const board = "d0000000-0000-4000-8000-000000000001"
const pump = "11111111-1111-4111-8111-111111111111"
const power = "22222222-2222-4222-8222-222222222221"
const energy = "22222222-2222-4222-8222-222222222223"
const day = 24 * 3600000

const panel = (id: string, type: DashboardWidget["type"], title: string, parameter = power): DashboardWidget => ({
  id, type, title, description: "", schema_version: 2,
  config: {
    sources: [{
      device_uuid: pump, parameter_uuid: parameter, device_name: "Pump 1", label: parameter === power ? "Power" : "Energy", unit: parameter === power ? "kW" : "kWh",
      data_type: "number", precision: 1, color: "#3987e5", base: { label: "Current", color: "#64748b" }, thresholds: [],
    }],
    ...(type === "consumption" && { bucket: "1d", period: "7d" }),
  },
})
const trend = panel("p-1", "timeseries", "Power of Pump 1")
const byDay = panel("p-2", "consumption", "Energy by day", energy)
const now = panel("p-3", "status", "Power now")

/** A proposal as the server keeps it. */
const kept = (id: string, status: string, change: object, result: object | null = null, section = "dashboard_change") => ({
  id, section, status, summary: "Pump room", draft_revision: 1, content_hash: `hash-${id}`, before: {}, evidence: [], diagnostics: [],
  changes: { dashboard: { uuid: board, name: "Pump room" }, renamed: false, panels: [], left_out: [], ...change },
  result, created_at: new Date(Date.now() - 200000).toISOString(),
})
const did = (change: string, widget: DashboardWidget) => ({ change, id: widget.id, type: widget.type, title: widget.title })
const savedAs = (revision: number, created = false) => ({ dashboard_uuid: board, name: "Pump room", revision, created })
const first = kept("one", "applied", { panels: [did("added", trend), did("added", byDay)], left_out: ["The running time above 8 kW"] }, savedAs(1, true))

async function setup(page: Page, { proposals = [] as object[], runs = [mockRun("r-1", "Keep this as a dashboard", "I saved Pump room for you.")], decide = undefined as undefined | ((path: string, body: any) => unknown) } = {}) {
  const errors: string[] = []
  page.on("pageerror", (error) => errors.push(error.message))
  page.on("console", (message) => {
    if (message.type() === "error" && !message.text().includes("Failed to load resource")) errors.push(message.text())
  })
  const context = {
    uuid: org, name: "Acme", slug: "acme",
    capabilities: { devices: { view: true, manage: true }, dashboards: { view: true, create: true, manage: false }, features: {} },
  }
  const dashboard: Dashboard = {
    uuid: board, name: "Pump room", access: "restricted", abilities: { edit: true, share: true, delete: true },
    widgets: [trend, byDay],
    layouts: { lg: [{ i: "p-1", x: 0, y: 0, w: 6, h: 12 }, { i: "p-2", x: 6, y: 0, w: 6, h: 12 }] },
    defaults: { range: { mode: "relative", preset: "24h" }, timezone: "utc", refresh: 0 },
    revision: 1, tags: [], folder: null, starred: false, last_viewed_at: null, created_by: 1, created_by_name: "Operator", updated_by_name: null,
    created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z",
  }
  const writes: { path: string; body: any }[] = []
  await page.route("**/api/**", async (route) => {
    const request = route.request()
    const url = new URL(request.url())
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
          generated_at: new Date().toISOString(), devices: { total: 1, online: 1, offline: 0, stale: 0, unknown: 0 },
          alerts: { active: 0, unacknowledged: 0, latest_active: [] }, automations: { active: 0, failed: 0, suspended: 0 }, discovery: { pending: 0 },
        },
      })
    if (path.includes("/dashboards")) {
      if (request.method() !== "GET") writes.push({ path: path.replace(/^.*\/dashboards/, ""), body: request.postDataJSON() })
      if (path.endsWith("/restore")) {
        Object.assign(dashboard, { revision: dashboard.revision + 1, widgets: [trend, byDay] })
        return json({ data: dashboard })
      }
      if (path.endsWith("/access")) return json({ data: { access: "restricted", owner: { id: 1, name: "Operator" }, shares: [] } })
      if (path.endsWith("/dashboards")) return json({ data: [dashboard] })
      if (path.endsWith(`/dashboards/${board}`)) return json({ data: dashboard })
      return json({ data: [] })
    }
    const query = Object.fromEntries(url.searchParams) as Record<string, string>
    const from = Date.parse(query.from), to = Date.parse(query.to)
    if (path.endsWith("/measurements/increase"))
      return json({
        data: {
          ...query, timezone: "UTC", unit: "kWh",
          points: [0, 1, 2, 3, 4, 5, 6].map((n) => ({ at: new Date(from + n * day).toISOString(), increase: 15 + n, samples: 24, resets: 0, partial: false })),
        },
      })
    if (path.endsWith("/measurements/history")) {
      const points = Array.from({ length: 60 }, (_, n) => ({ at: new Date(from + (n * (to - from)) / 60).toISOString(), value: 6 + Math.sin(n / 5), min: 5, max: 7, count: 1 }))
      return json({ data: [{ configuration_uuid: "c", unit: "kW", data_type: "number", points }] })
    }
    if (path.endsWith(`/devices/${pump}`))
      return json({
        data: {
          uuid: pump, code: "pump", name: "Pump 1", lifecycle: "active", presence: "online", last_seen_at: new Date().toISOString(),
          retention: { days: 400, source: "platform", cutoff: null }, reporting_timezone: "UTC", configurations: [], tags: [],
        },
      })
    return json({ data: [], meta: { total: 0, current_page: 1, last_page: 1 } })
  })
  const conversation: MockConversation = { id: "c-1", title: "The pumps", runs, detail: () => ({ proposals }) }
  const { requests } = await mockAssistant(page, { conversations: [conversation], ...(decide && { decide }) })
  return { errors, dashboard, proposals, writes, requests, conversation }
}
const whole = (page: Page) => page.goto(`${base}/assistant/c-1`)
const group = (page: Page, name: string) => page.getByRole("group", { name, exact: true })
const beside = (page: Page) => page.getByRole("complementary", { name: "Dashboard", exact: true })
const settled = (page: Page) =>
  page.evaluate(() => Promise.all(document.getAnimations().map((one) => one.finished.catch(() => null)))).catch(() => null)

test("a saved dashboard stands beside the conversation, with who opens it and what it leaves out", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const { errors } = await setup(page, { proposals: [first] })
  await whole(page)
  const card = group(page, "Saved Pump room")
  await expect(card.getByRole("list", { name: "Panels" }).getByRole("listitem")).toHaveText(["Power of Pump 1", "Energy by day"])
  await expect(card.getByRole("list", { name: "Not on the dashboard" })).toHaveText("The running time above 8 kW")
  await expect(card.getByText("Only you and people who manage dashboards can open it.")).toBeVisible()
  // There is nothing before the first version to go back to.
  await expect(card.getByRole("button", { name: "Undo this change" })).toHaveCount(0)

  const side = beside(page)
  await expect(side.getByRole("heading", { name: "Pump room" })).toBeVisible()
  await expect(side.getByText("Version 1. Only you and people who manage dashboards can open it.")).toBeVisible()
  await expect(side.getByRole("heading", { name: "Energy by day" })).toBeVisible()
  await expect(side.getByRole("img", { name: /over time/ })).toBeVisible()
  await settled(page)
  expect((await new AxeBuilder({ page }).include("main").analyze()).violations.map((one) => one.id)).toEqual([])

  // It can be put away, and shown again from its card.
  await side.getByRole("button", { name: "Close the dashboard" }).click()
  await expect(side).toHaveCount(0)
  await card.getByRole("button", { name: "Show beside" }).click()
  await expect(side.getByRole("heading", { name: "Energy by day" })).toBeVisible()

  // Share is the dashboard's own, and the person decides in it.
  await card.getByRole("button", { name: "Share" }).click()
  await expect(page.getByRole("dialog", { name: /Pump room/ })).toBeVisible()
  expect(errors).toEqual([])
})

test("a change is saved and shown at once, and can be taken back", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const { dashboard, proposals, writes, conversation, errors } = await setup(page, { proposals: [first] })
  await whole(page)
  await expect(beside(page).getByText("Version 1.")).toBeVisible()
  Object.assign(dashboard, { revision: 2, widgets: [trend, byDay, now], layouts: { lg: [...dashboard.layouts.lg!, { i: "p-3", x: 0, y: 12, w: 6, h: 12 }] } })
  conversation.runs!.push(mockRun("r-2", "Add the power now", "Added.", { created_at: new Date(Date.now() - 100000).toISOString() }))
  proposals.push({ ...kept("two", "applied", { panels: [did("added", now)] }, savedAs(2)), created_at: new Date(Date.now() - 90000).toISOString() })
  await page.reload()

  const card = group(page, "Changed Pump room")
  await expect(card.getByRole("list", { name: "What changes" })).toHaveText("Added Power now")
  await expect(group(page, "Saved Pump room").getByText("A later version is saved.")).toBeVisible()
  const side = beside(page)
  await expect(side.getByText("Version 2.")).toBeVisible()
  await expect(side.getByRole("heading", { name: "Power now" })).toBeVisible()
  await side.getByRole("button", { name: "Undo this change" }).click()
  await expect(side.getByText("Version 3.")).toBeVisible()
  await expect(side.getByRole("heading", { name: "Power now" })).toHaveCount(0)
  expect(writes).toEqual([{ path: `/${board}/revisions/1/restore`, body: { revision: 2 } }])
  // Only the latest version is the assistant's to take back.
  await expect(page.getByRole("button", { name: "Undo this change" })).toHaveCount(0)
  expect(errors).toEqual([])
})

/** A draft with the dashboard as it would be. */
const drafted = (id: string, status: string, over: object, widgets: DashboardWidget[], subject = "s-1") => ({
  ...kept(id, status, {
    document: {
      name: "Pump room", widgets, folder: null, tags: [], defaults: { range: { mode: "relative", preset: "24h" }, timezone: "utc", refresh: 0 },
      layouts: { lg: widgets.map((one, n) => ({ i: one.id, x: (n % 2) * 6, y: Math.floor(n / 2) * 12, w: 6, h: 12 })) },
    },
    ...over,
  }),
  subject_id: subject,
})

test("a new dashboard is seen before it is saved, and saved from beside the conversation", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const draft = drafted("five", "pending", { dashboard: { uuid: null, name: "Pump room" }, panels: [did("added", trend), did("added", byDay)], left_out: ["The running time above 8 kW"] }, [trend, byDay])
  const old = drafted("four", "superseded", { dashboard: { uuid: null, name: "Pump room" }, panels: [did("added", trend)] }, [trend])
  const decisions: any[] = []
  const { writes, errors } = await setup(page, {
    proposals: [old, draft],
    decide: (_, body) => {
      decisions.push(body)
      Object.assign(draft, { status: "applied", result: savedAs(1, true) })
      return { result: draft.result, run: null, notice: null }
    },
  })
  await whole(page)
  const card = group(page, "Draft of Pump room")
  await expect(card.getByRole("list", { name: "Panels" }).getByRole("listitem")).toHaveText(["Power of Pump 1", "Energy by day"])
  await expect(card.getByText("Once saved, only you and people who manage dashboards can open it.")).toBeVisible()
  // The one it went on from says nothing more, and what stands beside has the buttons.
  await expect(page.getByText(/was not saved/)).toHaveCount(0)
  await expect(card.getByRole("button", { name: "Save dashboard" })).toBeHidden()

  const side = beside(page)
  await expect(side.getByText(/^Draft, not saved yet\./)).toBeVisible()
  await expect(side.getByRole("img", { name: /over time/ })).toBeVisible()
  await expect(side.getByRole("heading", { name: "Energy by day" })).toBeVisible()
  await settled(page)
  expect((await new AxeBuilder({ page }).include("main").analyze()).violations.map((one) => one.id)).toEqual([])

  await side.getByRole("button", { name: "Full-size preview" }).click()
  const preview = page.getByRole("dialog", { name: "Pump room" })
  await expect(preview.getByRole("img", { name: /over time/ })).toBeVisible()
  await settled(page)
  expect((await new AxeBuilder({ page }).include('[role="dialog"]').analyze()).violations.map((one) => one.id)).toEqual([])
  await preview.getByRole("button", { name: "Back to the conversation" }).click()
  await expect(preview).toHaveCount(0)

  // Put away, the card has them, and shows it again.
  await side.getByRole("button", { name: "Close the draft" }).click()
  await expect(card.getByRole("button", { name: "Save dashboard" })).toBeVisible()
  await card.getByRole("button", { name: "Show beside" }).click()
  await side.getByRole("button", { name: "Save dashboard" }).click()
  await expect(group(page, "Saved Pump room")).toBeVisible()
  await expect(side.getByText("Version 1.")).toBeVisible()
  expect(decisions).toEqual([{ decision: "approve", content_hash: "hash-five", request_id: expect.any(String) }])
  expect(writes).toEqual([])
  expect(errors).toEqual([])
})

test("a change others would see says what changes and who they are, and is saved from its preview", async ({ page }) => {
  const waiting = drafted("three", "pending", {
    panels: [did("added", now), { ...did("changed", trend), what: ["ranges", "scale"] }, did("removed", byDay)], other: ["period"],
    audience: { everyone: false, people: ["Vik Rao"], roles: ["Moderator"] },
  }, [trend, now])
  const decisions: any[] = []
  const { requests, errors } = await setup(page, {
    proposals: [waiting],
    decide: (_, body) => {
      decisions.push(body)
      Object.assign(waiting, { status: "applied", result: savedAs(2) })
      return { result: waiting.result, run: null, notice: null }
    },
  })
  await page.goto(`${base}/devices`)
  await openConversation(page, "The pumps")
  const card = group(page, "Draft of Pump room")
  await expect(card.getByText("Vik Rao and everyone with the Moderator role can open this dashboard and will see the change.")).toBeVisible()
  await expect(card.getByRole("list", { name: "What changes" }).getByRole("listitem")).toHaveText([
    "Add Power now", "Change Power of Pump 1: colour ranges and scale", "Remove Energy by day", "Open with the last 24 hours",
  ])
  await card.getByRole("button", { name: "Preview" }).click()
  const preview = page.getByRole("dialog", { name: "Pump room" })
  await expect(preview.getByRole("heading", { name: "Power now" })).toBeVisible()
  await expect(preview.getByText("New", { exact: true })).toHaveCount(1)
  await expect(preview.getByText("Changed", { exact: true })).toHaveCount(1)
  expect(requests).toEqual([])
  await preview.getByRole("button", { name: "Save changes" }).click()
  await expect(preview).toHaveCount(0)
  await expect(group(page, "Changed Pump room")).toBeVisible()
  expect(decisions).toEqual([{ decision: "approve", content_hash: "hash-three", request_id: expect.any(String) }])
  expect(errors).toEqual([])
})

test("a draft can be discarded, and then stands no more beside the conversation", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const waiting = drafted("three", "pending", { panels: [did("added", now)] }, [trend, byDay, now])
  const decisions: string[] = []
  const { writes } = await setup(page, {
    proposals: [waiting],
    decide: (_, body) => {
      decisions.push(body.decision)
      waiting.status = "dismissed"
      return { result: null, run: null, notice: null }
    },
  })
  await whole(page)
  await beside(page).getByRole("button", { name: "Discard" }).click()
  await expect(page.getByText("Discarded a draft of Pump room")).toBeVisible()
  await expect(beside(page)).toHaveCount(0)
  expect(decisions).toEqual(["reject"])
  expect(writes).toEqual([])
})

test("a change the dashboard moved on from is not saved, and says so", async ({ page }) => {
  const waiting = drafted("three", "pending", { panels: [did("added", now)], audience: { everyone: true, people: [], roles: [] } }, [trend, byDay, now])
  await setup(page, {
    proposals: [waiting],
    decide: () => {
      waiting.status = "superseded"
      return { refused: 409, message: "This dashboard changed after the change was prepared, so it was not saved. Ask for it again." }
    },
  })
  await page.goto(`${base}/devices`)
  const assistant = await openConversation(page, "The pumps")
  await expect(assistant.getByText("Everyone in Acme can open this dashboard and will see the change.")).toBeVisible()
  await assistant.getByRole("button", { name: "Save changes" }).click()
  await expect(assistant.getByText(/This dashboard changed after the change was prepared/)).toBeVisible()
  await expect(assistant.getByText("A draft of Pump room was not saved")).toBeVisible()
  await expect(assistant.getByRole("button", { name: "Save changes" })).toHaveCount(0)
})

test("panels for a dashboard being edited join its draft, which Undo takes back", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const waiting = kept("four", "pending", { panels: [did("added", now)], widgets: [now] }, null, "dashboard_panels")
  const { writes, errors } = await setup(page, {
    proposals: [waiting],
    decide: () => {
      Object.assign(waiting, { status: "applied", result: { dashboard_uuid: board, panels: [now] } })
      return { result: waiting.result, run: null, notice: null }
    },
  })
  await page.goto(`${base}/devices`)
  const assistant = await openConversation(page, "The pumps")
  const card = group(page, "Panels for Pump room")
  await card.getByRole("link", { name: "Open the dashboard to add it" }).click()
  await expect(page).toHaveURL(new RegExp(`/dashboards/${board}`))
  await card.getByRole("button", { name: "Add to your draft" }).click()
  await expect(assistant.getByText("Added Power now to your draft of Pump room")).toBeVisible()
  const main = page.getByRole("main")
  await expect(main.getByRole("heading", { name: "Power now" })).toBeVisible()
  await expect(page.getByRole("button", { name: "Save dashboard" })).toBeEnabled()
  expect(writes).toEqual([])
  await page.getByRole("button", { name: "Undo", exact: true }).click()
  await expect(main.getByRole("heading", { name: "Power now" })).toHaveCount(0)
  expect(errors).toEqual([])
})

test("a panel that joins the draft while it is being saved stays in it, unsaved", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const late = panel("p-4", "status", "Power later")
  const waiting = [now, late].map((one, n) => kept(`four-${n}`, "pending", { panels: [did("added", one)], widgets: [one] }, null, "dashboard_panels"))
  const { dashboard, writes, errors } = await setup(page, {
    proposals: waiting,
    decide: (path) => {
      const n = waiting.findIndex((one) => path.includes(one.id))
      Object.assign(waiting[n], { status: "applied", result: { dashboard_uuid: board, panels: [[now, late][n]] } })
      return { result: waiting[n].result, run: null, notice: null }
    },
  })
  Object.assign(dashboard, { widgets: [trend], layouts: { lg: dashboard.layouts.lg!.slice(0, 1) } })
  let release = () => {}
  const held = new Promise<void>((resolve) => (release = resolve))
  await page.route(`**/dashboards/${board}`, async (route) => {
    if (route.request().method() !== "PUT") return route.fallback()
    await held
    const { revision, ...body } = route.request().postDataJSON()
    Object.assign(dashboard, body, { revision: revision + 1 })
    return route.fallback()
  })
  await page.goto(`${base}/dashboards/${board}`)
  await openConversation(page, "The pumps")
  const main = page.getByRole("main")
  await page.getByRole("button", { name: "Add to your draft" }).first().click()
  await expect(main.getByRole("heading", { name: "Power now" })).toBeVisible()
  const save = page.getByRole("button", { name: "Save dashboard" })
  await save.click()
  await page.getByRole("button", { name: "Add to your draft" }).click()
  await expect(main.getByRole("heading", { name: "Power later" })).toBeVisible()
  release()
  await expect(page.getByText("Dashboard saved")).toBeVisible()

  await expect(main.getByRole("heading", { name: "Power later" })).toBeVisible()
  await expect(save).toBeEnabled()
  await save.click()
  await expect.poll(() => writes.map(({ body }) => [body.revision, body.widgets.map((one: DashboardWidget) => one.title)])).toEqual([
    [1, ["Power of Pump 1", "Power now"]],
    [2, ["Power of Pump 1", "Power now", "Power later"]],
  ])
  await expect(save).toHaveCount(0)
  expect(errors).toEqual([])
})

test("Save and leave stays when a panel joined the draft during that save", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const late = panel("p-4", "status", "Power later")
  const waiting = [now, late].map((one, n) => kept(`five-${n}`, "pending", { panels: [did("added", one)], widgets: [one] }, null, "dashboard_panels"))
  const { dashboard, writes, errors } = await setup(page, {
    proposals: waiting,
    decide: (path) => {
      const n = waiting.findIndex((one) => path.includes(one.id))
      Object.assign(waiting[n], { status: "applied", result: { dashboard_uuid: board, panels: [[now, late][n]] } })
      return { result: waiting[n].result, run: null, notice: null }
    },
  })
  Object.assign(dashboard, { widgets: [trend], layouts: { lg: dashboard.layouts.lg!.slice(0, 1) } })
  let decided = () => {}
  let saved = () => {}
  const deciding = new Promise<void>((resolve) => (decided = resolve))
  const saving = new Promise<void>((resolve) => (saved = resolve))
  await page.goto(`${base}/dashboards/${board}`)
  await openConversation(page, "The pumps")
  const main = page.getByRole("main")
  await page.getByRole("button", { name: "Add to your draft" }).first().click()
  await expect(main.getByRole("heading", { name: "Power now" })).toBeVisible()

  // The second panel is on its way when the person leaves, and arrives while the dashboard is saved.
  await page.route("**/proposals/five-1/**", async (route) => {
    await deciding
    return route.fallback()
  })
  await page.route(`**/dashboards/${board}`, async (route) => {
    if (route.request().method() !== "PUT") return route.fallback()
    await saving
    const { revision, ...body } = route.request().postDataJSON()
    Object.assign(dashboard, body, { revision: revision + 1 })
    return route.fallback()
  }, { times: 2 })
  await expect(page.getByRole("button", { name: "Add to your draft" })).toHaveCount(1) // the first is settled
  await page.getByRole("button", { name: "Add to your draft" }).click()
  await page.getByRole("navigation", { name: "Workspace" }).getByRole("link", { name: "Devices", exact: true }).click()
  const ask = page.getByRole("alertdialog", { name: "Leave without saving?" })
  await ask.getByRole("button", { name: "Save and leave" }).click()
  await expect(ask.getByRole("button", { name: "Saving…" })).toBeVisible()
  decided()
  // Behind the question, so hidden from everyone but the draft.
  await expect(page.getByRole("heading", { name: "Power later", includeHidden: true })).toHaveCount(1)
  saved()

  await expect(ask.getByText("Your changes were saved, but more was added meanwhile.", { exact: false })).toBeVisible()
  await expect(page).toHaveURL(new RegExp(`/dashboards/${board}$`))
  // Asked again, that is saved too.
  await ask.getByRole("button", { name: "Save and leave" }).click()
  await expect(page).toHaveURL(/\/devices$/)
  expect(writes.filter(({ path }) => path === `/${board}`).map(({ body }) => body.widgets.map((one: DashboardWidget) => one.title))).toEqual([
    ["Power of Pump 1", "Power now"],
    ["Power of Pump 1", "Power now", "Power later"],
  ])
  expect(errors).toEqual([])
})

test("a panel changed in the editor keeps what the person set, and saving elsewhere waits for them", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  const hour = { ...trend, title: "Power by the hour" }
  const waiting = kept("six", "pending", { panels: [{ ...did("changed", hour), what: ["title"] }, did("removed", byDay)], widgets: [hour], before: [trend], removed: ["p-2"] }, null, "dashboard_panels")
  const { errors } = await setup(page, {
    proposals: [waiting],
    decide: () => {
      Object.assign(waiting, { status: "applied", result: { dashboard_uuid: board, panels: [hour] } })
      return { result: waiting.result, run: null, notice: null }
    },
  })
  await page.goto(`${base}/dashboards/${board}`)
  const assistant = await openConversation(page, "The pumps")
  await assistant.getByRole("button", { name: "Put into your draft" }).click()
  await expect(assistant.getByText("Changed Power by the hour and removed Energy by day in your draft of Pump room")).toBeVisible()
  const main = page.getByRole("main")
  await expect(main.getByRole("heading", { name: "Power by the hour" })).toBeVisible()
  await expect(main.getByRole("heading", { name: "Energy by day" })).toHaveCount(0)
  await page.getByRole("button", { name: "Undo", exact: true }).click()
  await expect(main.getByRole("heading", { name: "Power of Pump 1" })).toBeVisible()
  await expect(main.getByRole("heading", { name: "Energy by day" })).toBeVisible()
  expect(errors).toEqual([])
})

test("what panels cannot do becomes a request the person edits first", async ({ page }) => {
  const { requests } = await setup(page, {
    runs: [
      mockRun("r-1", "Rank the pumps", "No panel ranks devices yet.", {
        feature_request: { category: "ranking", title: "Rank devices by use", body: "I want to see which pumps use the most." },
      }),
    ],
  })
  await page.goto(`${base}/devices`)
  const assistant = await openConversation(page, "The pumps")
  await expect(assistant.getByText("Rank devices by use")).toBeVisible()
  await assistant.getByRole("button", { name: "Review and send as a request" }).click()
  await expect(page.getByRole("radio", { name: /Feature request/ })).toBeChecked()
  await expect(page.getByLabel("Title")).toHaveValue("Rank devices by use")
  await expect(page.getByRole("textbox", { name: "Description" })).toHaveText("I want to see which pumps use the most.")
  expect(page.url()).not.toContain("Rank")
  expect(requests).toEqual([])
})

test("on a phone the card opens the dashboard, and nothing overflows", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  const { errors } = await setup(page, { proposals: [first] })
  await whole(page)
  const card = group(page, "Saved Pump room")
  await expect(card.getByText("The running time above 8 kW")).toBeVisible()
  await expect(beside(page)).toBeHidden()
  await expect(card.getByRole("button", { name: "Show beside" })).toBeHidden()
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)
  await settled(page)
  expect((await new AxeBuilder({ page }).include("main").analyze()).violations.map((one) => one.id)).toEqual([])
  await card.getByRole("link", { name: "Open Pump room" }).click()
  await expect(page).toHaveURL(new RegExp(`/dashboards/${board}`))
  expect(errors).toEqual([])
})

test("on a phone a draft is previewed in the whole window", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  const draft = drafted("five", "pending", { dashboard: { uuid: null, name: "Pump room" }, panels: [did("added", trend), did("added", byDay)] }, [trend, byDay])
  const { errors } = await setup(page, { proposals: [draft] })
  await whole(page)
  const card = group(page, "Draft of Pump room")
  await expect(card.getByRole("button", { name: "Save dashboard" })).toBeVisible()
  await card.getByRole("button", { name: "Preview" }).click()
  const preview = page.getByRole("dialog", { name: "Pump room" })
  await expect(preview.getByRole("heading", { name: "Energy by day" })).toBeVisible()
  await expect(preview.getByRole("button", { name: "Save dashboard" })).toBeInViewport()
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)
  await settled(page)
  expect((await new AxeBuilder({ page }).include('[role="dialog"]').analyze()).violations.map((one) => one.id)).toEqual([])
  expect(errors).toEqual([])
})
