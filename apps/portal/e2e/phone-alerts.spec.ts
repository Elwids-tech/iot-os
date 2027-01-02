import { test, expect, type Page } from "@playwright/test"
import AxeBuilder from "@axe-core/playwright"
import { mockAssistant } from "./assistant-mock"
import { expectPhoneFit } from "./support/phone-fit"

/*
 * Alerts on a phone (spec 056, US2 and US3): the list, one alert, what I was told, the event
 * log, and pulling a page down. Nothing may look acknowledged before the API said so (SC-007).
 */

const org = "33b842d4-dbe9-44b7-a82f-8409bf31401a"
const base = `/organizations/${org}/alerts`
const id = (number: number) => `a0000000-0000-4000-8000-${String(number).padStart(12, "0")}`
const device = (number: number) => `d0000000-0000-4000-8000-${String(number).padStart(12, "0")}`
const workflow = "b0000000-0000-4000-8000-000000000001"
const parameter = "9e000000-0000-4000-8000-000000000001"
const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString()

type Item = Record<string, unknown> & { uuid: string; kind: string; condition: string; device_uuid: string | null; acknowledged_at: string | null; mine?: boolean; may_acknowledge?: boolean }
const shared = {
  severity: "warning", condition: "active", cleared_at: null, acknowledged_at: null, acknowledged_by: null, acknowledged_by_name: null,
  assignee: null, assigned_at: null, execution_stopped_reason: null, stopped_reason: null, muted: false, held: false, held_count: 0,
  site: { uuid: "s1", name: "North plant", timezone: "UTC" }, place: null, episode: 1,
}
const trigger = {
  readings: [{ device_uuid: device(1), parameter_uuid: parameter, name: "Temperature", unit: "°C" }],
  condition: { kind: "compare", operator: "gt", value: 5 }, sustained_seconds: null, window: null,
}
const warm = (number: number, room: string, extra: Record<string, unknown> = {}): Item => ({
  ...shared, uuid: id(number), kind: "workflow", severity: "critical", workflow_uuid: workflow, workflow_name: "Too warm", operation_uuid: id(900 + number),
  device_uuid: device(number), device_name: room, devices: [{ uuid: device(number), name: room }], devices_total: 1,
  place: { uuid: "p1", name: "Cold store", path: "North plant / Cold store" }, activated_at: ago(11), trigger, ...extra,
}) as Item
const quiet = (number: number, kind: string, name: string, extra: Record<string, unknown> = {}): Item => ({
  ...shared, uuid: id(number), kind, workflow_uuid: null, workflow_name: null, operation_uuid: null, device_uuid: kind === "device_offline" ? device(number) : null,
  device_name: kind === "device_offline" ? name : null, subject: { type: kind === "gateway_offline" ? "gateway" : "device", uuid: device(number), name },
  devices: [{ uuid: device(number), name }], devices_total: 1, activated_at: ago(40), offline_since: ago(42), last_seen_at: ago(45), last_observed_at: null,
  cause: "missed_check_in", threshold_seconds: 1020, threshold_automatic: true, reporting_interval_seconds: 240, poll_interval_seconds: null, grace_seconds: 120, ...extra,
}) as Item

const plant = (): Item[] => [
  warm(1, "Cold room 2", { mine: true, place: { uuid: "p1", name: "Cold store", path: "North plant / Cold store" } }),
  quiet(2, "device_offline", "Loading dock sensor", { mine: true }),
  quiet(3, "gateway_offline", "Yard gateway", {
    devices: Array.from({ length: 14 }, (_, index) => ({ uuid: device(100 + index), name: `Meter ${index + 1}` })), devices_total: 14,
  }),
  warm(4, "Cold room 4", { mine: true, acknowledged_at: ago(3), acknowledged_by: 2, acknowledged_by_name: "Maya", assignee: { id: 2, name: "Maya" }, assigned_at: ago(3) }),
  warm(5, "Cold room 2", { device_uuid: device(1), condition: "cleared", activated_at: ago(300), cleared_at: ago(289) }),
]

type Options = { alerts?: Item[]; manage?: boolean; readings?: boolean; assistant?: boolean; told?: number }
async function setup(page: Page, { alerts = plant(), manage = true, readings = true, assistant = true, told = 3 }: Options = {}) {
  const state = {
    alerts: alerts.map((alert) => ({ may_acknowledge: manage, ...alert })), acknowledgements: [] as Record<string, unknown>[], read: [] as Record<string, unknown>[], lists: 0, value: 8.44,
    /** Held until called, or refused with this status. */
    hold: null as Promise<void> | null, refuse: 0,
    errors: [] as string[],
  }
  page.on("pageerror", (error) => state.errors.push(error.message))
  const capabilities = { devices: { view: true, manage, activate: manage, connections: false, command: false }, dashboards: { view: true } }
  const context = { uuid: org, name: "Acme Plant Operations", slug: "acme", capabilities }
  const notification = (number: number, index: number) => ({
    id: `01J0000000000000000000000${9 - index}`, transition: index === 1 ? "cleared" : "activated", occurred_at: index < 2 ? ago(11 + index) : ago(60 * 30), read_at: index ? ago(1) : null,
    alert: { uuid: id(number), condition: "active", severity: "critical", kind: "workflow", subject: null }, workflow: { uuid: workflow, name: "Too warm" }, device: { uuid: device(number), name: "Cold room 2" },
  })
  await page.route("**/sanctum/**", (route) => route.fulfill({ status: 204 }))
  await page.route("**/api/**", async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const query = url.searchParams
    const path = url.pathname.replace(`/api/v1/organizations/${org}`, "")
    const body = request.postData() ? request.postDataJSON() : null
    const json = (data: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) })
    const pageOf = (rows: unknown[]) => {
      const size = Number(query.get("per_page") ?? 25)
      const at = Number(query.get("page") ?? 1)
      return json({ data: rows.slice((at - 1) * size, at * size), meta: { current_page: at, last_page: Math.max(1, Math.ceil(rows.length / size)), total: rows.length, per_page: size } })
    }
    const waiting = state.alerts.filter((alert) => alert.mine && alert.condition === "active" && !alert.acknowledged_at).length
    const summary = { unread: 1, newest_unread_activation_id: null, waiting }
    if (url.pathname === "/api/v1/me")
      return json({ data: { id: 1, name: "Sam", email: "sam@example.test", email_verified_at: "2026-01-01", is_super_admin: false, capabilities: { platform_administration: false }, organizations: [context] } })
    if (path === "/context") return json({ data: context })
    if (path === "/alert-notifications/summary") return json({ data: summary })
    if (path === "/alert-notifications/read") {
      state.read.push(body)
      return json({ data: { ...summary, unread: 0 } })
    }
    if (path === "/alert-notifications") return json({ data: Array.from({ length: told }, (_, index) => notification(1, index)), meta: { current_page: 1, last_page: 1, total: told } })
    const matching = (q: URLSearchParams) =>
      state.alerts.filter(
        (alert) =>
          (!q.get("condition") || alert.condition === q.get("condition")) &&
          (q.get("for") !== "me" || alert.mine) &&
          (!q.get("acknowledged") || (q.get("acknowledged") === "1") === Boolean(alert.acknowledged_at)) &&
          (!q.get("device") || alert.device_uuid === q.get("device")) &&
          (!q.get("workflow") || alert.workflow_uuid === q.get("workflow")) &&
          (!q.getAll("kind[]").length || q.getAll("kind[]").includes(alert.kind)) &&
          [alert.workflow_name, alert.device_name].join(" ").toLowerCase().includes((q.get("search") ?? "").toLowerCase()),
      )
    if (path === "/alerts") {
      state.lists++
      const rows = matching(query)
      if (query.get("group") !== "source") return pageOf(rows)
      const groups = new Map<string, Item[]>()
      for (const alert of rows) {
        const key = `${alert.kind}|${(alert.subject as { uuid: string } | undefined)?.uuid ?? alert.device_uuid}`
        groups.set(key, [...(groups.get(key) ?? []), alert])
      }
      return pageOf(
        [...groups.values()].map((items) => ({
          kind: items[0].kind, workflow_uuid: items[0].workflow_uuid, device_uuid: items[0].device_uuid, occurrences: items.length,
          unacknowledged: items.filter((item) => !item.acknowledged_at).length, active: items.filter((item) => item.condition === "active").length,
          first_activated_at: items.at(-1)!.activated_at, last_activated_at: items[0].activated_at, latest: items[0],
        })),
      )
    }
    if (path === "/alert-readings" || path === "/alerts/readings") {
      const asked = [...(body?.alert_uuids ?? []), ...query.getAll("alerts[]"), ...query.getAll("alert_uuids[]")]
      return json({
        data: asked.map((uuid) => ({
          alert_uuid: uuid,
          watched: { device_uuid: device(1), parameter_uuid: parameter, name: "Temperature", unit: "°C", precision: 1, limit: trigger.condition, sustained_seconds: null },
          reading: readings ? { value: state.value, quality: "good", uncertain: false, source_bad: false, observed_at: new Date().toISOString(), received_at: new Date().toISOString() } : null,
        })),
        meta: { readings_available: readings },
      })
    }
    const acknowledge = async (items: Item[]) => {
      await state.hold
      if (state.refuse) return json({ message: "You may not acknowledge this alert." }, state.refuse).then(() => true)
      for (const item of items) if (!item.acknowledged_at) Object.assign(item, { acknowledged_at: new Date().toISOString(), acknowledged_by: 1, acknowledged_by_name: "Sam" })
      return false
    }
    if (path === "/alerts/acknowledge") {
      state.acknowledgements.push(body)
      const items = state.alerts.filter((alert) => body.alert_uuids?.includes(alert.uuid))
      // One that the person may not acknowledge refuses them all.
      if (items.some((item) => !item.may_acknowledge)) return json({ message: "" }, 403)
      return (await acknowledge(items)) || json({ data: { acknowledged: items.length } })
    }
    const one = path.match(/^\/alerts\/([0-9a-f-]{36})(\/.*)?$/)
    if (one) {
      const alert = state.alerts.find((item) => item.uuid === one[1])
      if (!alert) return json({ message: "Not Found" }, 404)
      if (one[2] === "/acknowledge") return (await acknowledge([alert])) || json({ data: alert })
      if (one[2] === "/comments") return json({ data: [{ uuid: "c1", author_name: "Maya", body: "Door was left open", created_at: ago(2) }], meta: { current_page: 1, last_page: 1, total: 1 } })
      if (one[2] === "/deliveries")
        return json({ data: [{ uuid: "e1", channel: "push", type: "activated", recipient_name: "Sam", status: "failed", attempts: 1, retry_generation: 0, diagnostic: "push service didn't answer", devices_reached: 0, devices_total: 1, history: [{ attempt: 1, status: "unanswered", created_at: ago(10), device_label: null }] }] })
      return json({ data: alert })
    }
    if (path.includes("/measurements/history"))
      return json({ data: [{ parameter_uuid: parameter, points: Array.from({ length: 24 }, (_, index) => ({ at: ago(72 - index * 3), value: index < 20 ? 3 + index * 0.05 : 5 + index * 0.14 })) }] })
    if (path === "/dashboards") return json({ data: [{ uuid: "f1", name: "Cold chain", widgets: [{ config: { sources: [{ device_uuid: device(1) }] } }] }] })
    if (url.pathname === "/api/v1/notifications/events") {
      const event = (number: number, extra: Record<string, unknown>) => ({
        uuid: `e${number}`, source: "workflow", severity: "critical", status: "firing", active: true, title: "Too warm", summary: "Cold room 2 went above 5 °C.", service: null, environment: null,
        link: `${base}/${id(1)}`, labels: null, occurred_at: ago(11), last_seen_at: ago(11), occurrences: 1, ...extra,
      })
      const events = [event(1, {}), event(2, { source: "service", severity: "warning", active: false, status: "resolved", title: "ApiUnhealthy", summary: "API readiness restored", service: "api", link: null, occurred_at: ago(60 * 30), occurrences: 2 })]
        .filter((item) => !query.get("severity") || item.severity === query.get("severity"))
      return json({ data: events, summary: { critical: 1, warning: 0, info: 0, resolved: 1, sources: { workflow: 1, service: 0, watchdog: 0, connectivity: 0 } }, meta: { current_page: 1, last_page: 1, total: events.length } })
    }
    return json({ data: [], meta: { current_page: 1, last_page: 1, total: 0 } })
  })
  await mockAssistant(page, { enabled: assistant, readings: { enabled: true, may_change: false } })
  return state
}

const settled = (page: Page) =>
  page.waitForFunction(() => document.getAnimations().every((animation) => animation.playState !== "running" || animation.effect?.getTiming().iterations === Infinity))
async function accessible(page: Page) {
  await settled(page)
  const { violations } = await new AxeBuilder({ page }).analyze()
  expect(violations.filter((found) => found.impact === "serious" || found.impact === "critical").map((found) => `${found.id}: ${found.nodes.map((node) => node.target).join(", ")}`)).toEqual([])
}
const view = (page: Page, name: string) => page.getByRole("radiogroup", { name: "Alerts to show" }).getByRole("radio", { name: new RegExp(`^${name}`) })
const open = (page: Page) => page.getByRole("list", { name: /^Alerts, \d+ not acknowledged$/ })
const done = (page: Page) => page.getByRole("list", { name: /^Alerts, \d+ acknowledged, still active$/ })
const more = (page: Page) => page.getByRole("button", { name: "More actions" })

test.use({ viewport: { width: 390, height: 844 }, hasTouch: true })

test("opens on what waits for me, saying why, with the first alert in the top quarter", async ({ page }) => {
  const state = await setup(page)
  await page.goto(base)
  const first = open(page).getByRole("listitem").first()
  await expect(first).toContainText("Too warm — Cold room 2")
  await expect(first).toContainText("8.4 °C, limit 5.0 °C")
  await expect(first).toContainText(/Critical · Cold store · 11 min/)
  await expect(open(page).getByRole("listitem")).toHaveCount(2)
  await expect(open(page).getByRole("listitem").nth(1)).toContainText(/Last heard /)
  await expect(page.getByRole("heading", { name: "2 not acknowledged" })).toBeVisible()
  await expect(done(page).getByRole("listitem")).toContainText("with Maya")
  // The view counts rows, as the headings do: a source that repeated counts once.
  await expect(view(page, "For you")).toHaveAccessibleName(/\b3$/)
  // SC-002: within the top quarter of 844 px, and no bell (FR-018).
  expect((await first.boundingBox())!.y).toBeLessThan(844 / 4)
  await expect(page.getByRole("button", { name: /^Notifications/ })).toHaveCount(0)
  await expect(page).toHaveURL(new RegExp(`${base}$`))
  await expectPhoneFit(page)
  await accessible(page)
  await view(page, "All active").click()
  await expect(open(page).getByRole("listitem")).toHaveCount(3)
  await expect(open(page)).toContainText("14 devices behind it, last heard")
  await view(page, "Cleared").click()
  await expect(page.getByRole("list", { name: "Alerts, 1 cleared" })).toContainText("Cleared after 11 min")
  expect(state.errors).toEqual([])
})

test("opens on all active when nothing waits for me, and an address wins", async ({ page }) => {
  await setup(page, { alerts: plant().map((alert) => ({ ...alert, mine: false })) })
  await page.goto(base)
  await expect(open(page).getByRole("listitem")).toHaveCount(3)
  await expect(view(page, "All active")).toBeChecked()
  await page.goto(`${base}?for=me`)
  await expect(page.getByText("Nothing waits for you")).toBeVisible()
  await expectPhoneFit(page)
  await page.getByRole("button", { name: "See all active" }).click()
  await expect(open(page).getByRole("listitem")).toHaveCount(3)
  await page.goto(`${base}?search=dock`)
  await expect(view(page, "All active")).toBeChecked()
  await expect(open(page).getByRole("listitem")).toHaveCount(1)
})

test("a row shows an alert as acknowledged only once the platform said so", async ({ page }) => {
  const state = await setup(page)
  let answer = () => {}
  state.hold = new Promise((resolve) => (answer = resolve))
  await page.goto(base)
  await expect(page.getByRole("link", { name: /^Alerts.*2/ })).toBeVisible()
  await open(page).getByRole("button", { name: "Acknowledge Too warm — Cold room 2" }).click()
  await expect(page.getByRole("button", { name: "Acknowledging Too warm — Cold room 2" })).toBeVisible()
  await page.waitForTimeout(300)
  await expect(open(page).getByRole("listitem")).toHaveCount(2)
  await expect(done(page).getByRole("listitem")).toHaveCount(1)
  answer()
  await expect(done(page).getByRole("listitem")).toHaveCount(2)
  await expect(open(page).getByRole("listitem")).toHaveCount(1)
  await expect(page.getByText("Acknowledged Too warm — Cold room 2.")).toBeVisible()
  await expect(page.getByRole("link", { name: /^Alerts.*1/ })).toBeVisible()
  expect(state.acknowledgements).toEqual([{ alert_uuids: [id(1)] }])
  expect(state.errors).toEqual([])
})

test("a refusal stays on its row, which does not move", async ({ page }) => {
  const state = await setup(page)
  state.refuse = 403
  await page.goto(base)
  await open(page).getByRole("button", { name: "Acknowledge Too warm — Cold room 2" }).click()
  const row = open(page).getByRole("listitem").first()
  await expect(row.getByRole("alert")).toContainText("Not acknowledged. You do not have permission")
  await expect(row.getByRole("button", { name: "Acknowledge Too warm — Cold room 2" })).toBeVisible()
  await expect(open(page).getByRole("listitem")).toHaveCount(2)
  await expectPhoneFit(page)
  // Trying again takes the old reason away.
  state.refuse = 0
  await row.getByRole("button", { name: /^Acknowledge/ }).click()
  await expect(done(page).getByRole("listitem")).toHaveCount(2)
  await expect(page.getByRole("alert")).toHaveCount(0)
})

test("repeats share a row and are acknowledged together, only those the list shows", async ({ page }) => {
  const again = (number: number, mine: boolean) => warm(number, "Cold room 2", { device_uuid: device(1), mine, activated_at: ago(number) })
  const state = await setup(page, { alerts: [again(11, true), again(12, true), again(13, false)] })
  await page.goto(base)
  await expect(open(page).getByRole("listitem")).toContainText("2 times")
  await open(page).getByRole("button", { name: "Acknowledge 2 alerts of Too warm — Cold room 2" }).click()
  await expect(page.getByText("Acknowledged 2 alerts.")).toBeVisible()
  expect(state.acknowledgements).toEqual([{ alert_uuids: [id(11), id(12)] }])
  expect(state.alerts.find((alert) => alert.uuid === id(13))!.acknowledged_at).toBeNull()
})

test("selecting acknowledges several, after asking", async ({ page }) => {
  const state = await setup(page)
  await page.goto(`${base}?condition=active`)
  await expect(open(page)).toBeVisible()
  await expect(page.getByRole("checkbox")).toHaveCount(0)
  await more(page).click()
  await page.getByRole("button", { name: "Select", exact: true }).click()
  await expect(page.getByRole("heading", { level: 1, name: "Select" })).toBeVisible()
  await page.getByRole("checkbox", { name: "Select Too warm — Cold room 2" }).click()
  // The whole row ticks, and does not open.
  await page.getByText("Device offline — Loading dock sensor").click()
  await expect(page.getByRole("heading", { level: 1, name: "2 selected" })).toBeVisible()
  await expect(page.getByRole("checkbox", { name: "Select Too warm — Cold room 4" })).toBeDisabled()
  await expectPhoneFit(page)
  await accessible(page)
  await page.getByRole("button", { name: "Acknowledge 2 alerts" }).click()
  await page.getByRole("alertdialog").getByRole("button", { name: "Acknowledge" }).click()
  await expect(page.getByText("Acknowledged 2 alerts.")).toBeVisible()
  await expect(page.getByRole("heading", { level: 1, name: "Alerts" })).toBeVisible()
  expect(state.acknowledgements).toEqual([{ alert_uuids: [id(1), id(2)] }])
  // Selecting stops without doing anything.
  await more(page).click()
  await page.getByRole("button", { name: "Select", exact: true }).click()
  await page.getByRole("button", { name: "Stop selecting" }).click()
  await expect(page.getByRole("checkbox")).toHaveCount(0)
})

test("search, filters, sorting and what else Alerts had are in the header", async ({ page }) => {
  await setup(page)
  await page.goto(base)
  await expect(open(page)).toBeVisible()
  await page.getByRole("button", { name: "Search alerts" }).click()
  await page.getByRole("searchbox", { name: "Search alerts" }).fill("dock")
  await expect(open(page).getByRole("listitem")).toHaveCount(1)
  // It narrowed the view that showed, not all active ones.
  await expect(page).toHaveURL(/for=me/)
  await expectPhoneFit(page)
  await page.getByRole("button", { name: "Cancel" }).click()
  await expect(open(page).getByRole("listitem")).toHaveCount(2)
  await page.getByRole("button", { name: "Filters", exact: true }).click()
  const sheet = page.getByRole("dialog", { name: "Filter alerts" })
  for (const name of ["Show", "Acknowledgement", "Kind", "Device", "Place, and below", "Workflow", "Repeats"]) await expect(sheet.getByText(name, { exact: true }).first()).toBeVisible()
  await expect(sheet.getByRole("checkbox", { name: "Opened while muted" })).toBeVisible()
  await expectPhoneFit(page)
  await sheet.getByRole("radio", { name: "Both" }).click()
  await page.keyboard.press("Escape")
  await expect(page.getByRole("list", { name: "Alerts, 4 alerts" })).toBeVisible()
  await expect(page.getByRole("group", { name: "Active filters" })).toContainText("Active and cleared")
  await more(page).click()
  const list = page.getByRole("dialog", { name: "More actions" })
  for (const name of ["What I was told", "Event log", "Notification settings"]) await expect(list.getByRole("link", { name })).toBeVisible()
  await expectPhoneFit(page)
  await list.getByRole("button", { name: "Show oldest first" }).click()
  await expect(page).toHaveURL(/sort=activated/)
})

test("someone who may not acknowledge gets no checks, no selecting and no button", async ({ page }) => {
  await setup(page, { manage: false })
  await page.goto(base)
  await expect(open(page).getByRole("listitem")).toHaveCount(2)
  await expect(page.getByRole("button", { name: /^Acknowledge/ })).toHaveCount(0)
  await more(page).click()
  await expect(page.getByRole("link", { name: "Event log" })).toBeVisible()
  await expect(page.getByRole("button", { name: "Select", exact: true })).toHaveCount(0)
  await page.goto(`${base}/${id(1)}`)
  await expect(page.getByRole("heading", { level: 1, name: "Too warm — Cold room 2" })).toBeVisible()
  await expect(page.getByRole("button", { name: "Acknowledge alert" })).toHaveCount(0)
  await expect(page.getByRole("button", { name: "Ask why" })).toBeVisible()
})

test("when readings cannot be read the list still says what it knows", async ({ page }) => {
  await setup(page, { readings: false })
  await page.goto(base)
  await expect(page.getByText("Readings cannot be read right now.")).toBeVisible()
  await expect(open(page).getByRole("listitem").first()).toContainText("Limit 5.0 °C")
  await expectPhoneFit(page)
})

test("a viewer acknowledges what told them, a repeat among their own too", async ({ page }) => {
  const told = { mine: true, may_acknowledge: true }
  const state = await setup(page, {
    manage: false,
    alerts: [
      warm(11, "Cold room 2", { ...told, device_uuid: device(1) }),
      warm(12, "Cold room 2", { ...told, device_uuid: device(1), activated_at: ago(30) }),
      // Assigned to them, which tells nobody: it is theirs, but not theirs to acknowledge.
      warm(13, "Cold room 2", { mine: true, device_uuid: device(1), activated_at: ago(50) }),
      warm(14, "Cold room 4"),
    ],
  })
  await page.goto(`${base}?for=me`)
  await open(page).getByRole("button", { name: /^Acknowledge .*Cold room 2$/ }).click()
  await expect(page.getByText("Acknowledged 2 alerts.")).toBeVisible()
  expect(state.acknowledgements).toEqual([{ alert_uuids: [id(11), id(12)] }])

  // Among everybody's, a source of several can hold some that did not tell them.
  for (const alert of state.alerts) alert.acknowledged_at = null
  await page.goto(`${base}?condition=active`)
  await expect(page.getByRole("link", { name: /Cold room 4/ })).toBeVisible()
  await expect(page.getByRole("button", { name: /^Acknowledge/ })).toHaveCount(0)

  await page.goto(`${base}/${id(11)}`)
  await page.getByRole("button", { name: "Acknowledge alert" }).click()
  await expect(page.getByRole("status").filter({ hasText: /Acknowledged by Sam, / })).toBeVisible()
  await expect(page.getByRole("combobox", { name: "Assignee" })).toHaveCount(0)
  expect(state.errors).toEqual([])
})

test("one alert says what happened first, and is acknowledged under the thumb", async ({ page }) => {
  const state = await setup(page)
  let answer = () => {}
  state.hold = new Promise((resolve) => (answer = resolve))
  await page.goto(`${base}/${id(1)}`)
  const detail = page.getByRole("region", { name: "Alert detail" })
  await expect(page.getByRole("heading", { level: 1, name: "Too warm — Cold room 2" })).toBeVisible()
  await expect(detail.getByText(/^Active for 11 min/)).toBeVisible()
  const happened = detail.getByRole("region", { name: "What happened" })
  await expect(happened).toContainText("8.4 °C")
  await expect(happened).toContainText(/Latest Temperature, /)
  await expect(happened).toContainText("Temperature went above 5 °C.")
  await expect(happened.getByRole("img", { name: /around this alert/ })).toBeInViewport({ ratio: 1 })
  // Everything the page had is still here (US3, scenario 2).
  for (const label of ["Device", "Place", "Assigned to", "Automation", "Dashboards", "Activated", "Acknowledgement"]) await expect(detail.getByText(label, { exact: true }).first()).toBeVisible()
  await expect(detail.getByRole("link", { name: "Cold room 2", exact: true })).toBeVisible()
  await expect(detail.getByRole("link", { name: "Cold chain" })).toBeVisible()
  await expect(detail.getByRole("combobox", { name: "Assignee" })).toBeVisible()
  await expect(detail.getByText("Door was left open")).toBeVisible()
  await expect(detail.getByLabel("Add a comment")).toBeVisible()
  await expect(detail.getByRole("button", { name: "Retry push" })).toBeVisible()
  await expect(detail.getByRole("button", { name: /^Raised 2 times/ })).toBeVisible()
  await expectPhoneFit(page)
  await accessible(page)
  await expect.poll(() => state.read).toEqual([{ alert_uuid: id(1) }])
  const button = page.getByRole("button", { name: "Acknowledge alert" })
  await expect(button).toBeInViewport({ ratio: 1 })
  // The page's own bar takes the tab bar's place.
  await expect(page.getByRole("navigation", { name: "Main", exact: true })).toBeHidden()
  await button.click()
  await expect(page.getByRole("button", { name: "Acknowledging…" })).toBeDisabled()
  await expect(page.getByText(/Acknowledged by/)).toHaveCount(0)
  answer()
  await expect(page.getByRole("status").filter({ hasText: /Acknowledged by Sam, / })).toBeInViewport({ ratio: 1 })
  await expect(page.getByRole("button", { name: "Ask why" })).toBeInViewport({ ratio: 1 })
  await expectPhoneFit(page)
  expect(state.errors).toEqual([])
})

test("a refused acknowledgement is said over the button", async ({ page }) => {
  const state = await setup(page)
  state.refuse = 403
  await page.goto(`${base}/${id(1)}`)
  await page.getByRole("button", { name: "Acknowledge alert" }).click()
  await expect(page.getByRole("alert").filter({ hasText: "You do not have permission" })).toBeInViewport({ ratio: 1 })
  await expect(page.getByRole("button", { name: "Acknowledge alert" })).toBeEnabled()
  await expect(page.getByText(/Acknowledged by/)).toHaveCount(0)
})

test("an offline alert, a gateway's and a cleared one each say their own", async ({ page }) => {
  await setup(page)
  await page.goto(`${base}/${id(2)}`)
  const detail = page.getByRole("region", { name: "Alert detail" })
  await expect(detail.getByText(/^Loading dock sensor has been offline since /)).toBeVisible()
  await expect(detail.getByText("Missed check-in")).toBeVisible()
  await detail.getByRole("button", { name: "Offline details" }).click()
  await expect(detail.getByText("Reporting interval", { exact: true })).toBeVisible()
  await expectPhoneFit(page)
  await page.goto(`${base}/${id(3)}`)
  await expect(detail.getByText("Gateway", { exact: true })).toBeVisible()
  await expect(detail.getByRole("link", { name: /^Meter/ })).toHaveCount(5)
  await detail.getByRole("button", { name: "Show all 14" }).click()
  await expect(detail.getByRole("link", { name: /^Meter/ })).toHaveCount(14)
  await expectPhoneFit(page)
  await page.goto(`${base}/${id(5)}`)
  await expect(detail.getByText(/^Cleared after 11 min/)).toBeVisible()
  await expect(detail.getByText(/^Cleared at .*, after 11 min\.$/)).toBeVisible()
  await expect(page.getByRole("button", { name: "Acknowledge alert" })).toBeVisible()
  await accessible(page)
})

test("Ask why writes the question without sending it, and is absent without the assistant", async ({ page }) => {
  await setup(page)
  const sent: string[] = []
  page.on("request", (request) => request.method() === "POST" && /assistant\/.*(messages|conversations)/.test(request.url()) && sent.push(request.url()))
  await page.goto(`${base}/${id(1)}`)
  await page.getByRole("button", { name: "Ask why" }).click()
  const panel = page.getByRole("dialog").filter({ has: page.getByRole("textbox") })
  await expect(panel.getByRole("textbox").first()).toContainText("Why was this alert raised")
  await expect(panel.getByRole("button", { name: /^Sees/ })).toContainText("Too warm — Cold room 2")
  expect(sent).toEqual([])
  await setup(page, { assistant: false })
  await page.goto(`${base}/${id(1)}`)
  await expect(page.getByRole("button", { name: "Acknowledge alert" })).toBeVisible()
  await expect(page.getByRole("button", { name: "Ask why" })).toHaveCount(0)
})

test("What I was told has what the bell had", async ({ page }) => {
  const state = await setup(page)
  await page.goto(base)
  await more(page).click()
  await page.getByRole("link", { name: "What I was told" }).click()
  await expect(page.getByRole("heading", { level: 1, name: "What I was told" })).toBeVisible()
  await expect(page.getByRole("list", { name: "What I was told, Today" }).getByRole("listitem")).toHaveCount(2)
  await expect(page.getByRole("listitem").filter({ hasText: "Unread" })).toHaveCount(1)
  const sound = page.getByRole("switch", { name: /^Sound for new alerts/ })
  const before = await sound.isChecked()
  await sound.click()
  await expect(sound).toBeChecked({ checked: !before })
  await expect(page.getByRole("link", { name: "My notifications" })).toBeVisible()
  await expectPhoneFit(page)
  await accessible(page)
  await page.getByRole("button", { name: "Mark all read" }).click()
  await expect.poll(() => state.read.at(-1)).toHaveProperty("up_to")
  await page.getByRole("link", { name: "Too warm" }).first().click()
  await expect(page).toHaveURL(`${base}/${id(1)}`)
  // A computer has the bell instead.
  await page.setViewportSize({ width: 1280, height: 800 })
  await page.goto(`${base}/told`)
  await expect(page).toHaveURL(base)
  await expect(page.getByRole("button", { name: /^Notifications/ })).toBeVisible()
})

test("the event log reads by day and opens an event in full", async ({ page }) => {
  await setup(page)
  await page.goto(`${base}/events`)
  await expect(page.getByRole("list", { name: "Event log, Today" }).getByRole("listitem")).toContainText("Cold room 2 went above 5 °C.")
  await expect(page.getByRole("list", { name: /^Event log, / })).toHaveCount(2)
  await expectPhoneFit(page)
  await accessible(page)
  await page.getByRole("button", { name: "Too warm" }).click()
  await expect(page.getByRole("dialog").getByRole("link", { name: "Open alert" })).toBeVisible()
  await page.keyboard.press("Escape")
  await page.getByRole("button", { name: "Filters", exact: true }).click()
  await page.getByRole("dialog").getByRole("combobox", { name: "Severity" }).click()
  await page.getByRole("option", { name: "Critical (1 active)" }).click()
  await page.getByRole("button", { name: "Done" }).click()
  await expect(page.getByRole("list", { name: /^Event log, / })).toHaveCount(1)
  await page.getByRole("link", { name: "Back to Alerts" }).click()
  await expect(page).toHaveURL(base)
})

for (const size of [{ width: 320, text: false }, { width: 360, text: true }])
  test(`fits ${size.width} px${size.text ? " with text at 200%" : ""}`, async ({ page }) => {
    await page.setViewportSize({ width: size.width, height: 760 })
    if (size.text)
      await page.addInitScript(() => {
        const enlarge = () => document.documentElement?.style.setProperty("font-size", "200%")
        enlarge()
        document.addEventListener("DOMContentLoaded", enlarge)
      })
    await setup(page)
    for (const [path, shown] of [["", "Too warm — Cold room 2"], [`/${id(1)}`, "Too warm — Cold room 2"], ["/told", "What I was told"], ["/events", "Event log"]] as const) {
      await page.goto(base + path)
      await expect(page.getByText(shown).first()).toBeVisible()
      await expectPhoneFit(page)
    }
  })

test.describe("pulling a page down", () => {
  /** A finger on `selector` that moves `by` px down in steps, and lets go unless told not to. */
  const pull = (page: Page, by: number, selector = "[data-slot=phone-list]", letGo = true) =>
    page.evaluate(
      async ([by, selector, letGo]) => {
        const target = document.querySelector(selector as string)!
        const box = target.getBoundingClientRect()
        const at = (y: number) => [new Touch({ identifier: 1, target, clientX: box.x + 40, clientY: box.y + 20 + y })]
        const send = (type: string, y: number) =>
          target.dispatchEvent(new TouchEvent(type, { bubbles: true, cancelable: true, touches: type === "touchend" ? [] : at(y), changedTouches: at(y) }))
        send("touchstart", 0)
        for (let step = 1; step <= 10; step++) {
          send("touchmove", ((by as number) / 10) * step)
          await new Promise(requestAnimationFrame)
        }
        if (letGo) send("touchend", by as number)
      },
      [by, selector, letGo] as const,
    )
  const installed = (page: Page) => page.addInitScript(() => Object.defineProperty(navigator, "standalone", { value: true }))
  const mark = (page: Page) => page.locator("[data-slot=pull-to-refresh]")

  test("asks for the page again in the installed app", async ({ page }) => {
    await installed(page)
    const state = await setup(page)
    await page.goto(base)
    await expect(open(page).getByRole("listitem").first()).toContainText("8.4 °C")
    state.value = 9.12
    // Not far enough: nothing happens.
    await pull(page, 60)
    await expect(mark(page)).toHaveAttribute("data-state", "idle")
    await pull(page, 260, undefined, false)
    await expect(mark(page)).toHaveAttribute("data-state", "ready")
    await expect(mark(page)).toBeInViewport()
    await pull(page, 260)
    await expect(mark(page)).toHaveAttribute("data-state", "refreshing")
    await expect(page.getByRole("status").filter({ hasText: "Refreshing" })).toHaveCount(1)
    await expect(open(page).getByRole("listitem").first()).toContainText("9.1 °C", { timeout: 4000 })
    await expect(mark(page)).toHaveAttribute("data-state", "idle")
    // Pushing up, and pulling on a page that is scrolled, are ordinary scrolling.
    await pull(page, -200)
    await expect(mark(page)).toHaveAttribute("data-state", "idle")
    expect(state.errors).toEqual([])
  })

  test("leaves a sheet, a page with unsaved words, and a browser's tab alone", async ({ page }) => {
    await installed(page)
    await setup(page)
    await page.goto(base)
    await page.getByRole("button", { name: "Filters", exact: true }).click()
    await expect(page.getByRole("dialog", { name: "Filter alerts" })).toBeVisible()
    await pull(page, 260, "[data-slot=filter-sheet]")
    await expect(mark(page)).toHaveAttribute("data-state", "idle")
    await page.goto(`${base}/${id(1)}`)
    await expect(mark(page)).toHaveCount(1)
    await page.getByLabel("Add a comment").fill("Checking the door")
    await expect(mark(page)).toHaveCount(0)
  })

  test("is not there in a browser's tab, which reloads by itself", async ({ page }) => {
    await setup(page)
    await page.goto(base)
    await expect(open(page)).toBeVisible()
    await expect(mark(page)).toHaveCount(0)
  })
})
