import { expect, type Page } from "@playwright/test"
import AxeBuilder from "@axe-core/playwright"
import { mockAssistant } from "../assistant-mock"

/* An organization with alerts, for the phone tests of Alerts and Home (spec 056). */

export const org = "33b842d4-dbe9-44b7-a82f-8409bf31401a"
export const base = `/organizations/${org}/alerts`
export const id = (number: number) => `a0000000-0000-4000-8000-${String(number).padStart(12, "0")}`
export const device = (number: number) => `d0000000-0000-4000-8000-${String(number).padStart(12, "0")}`
export const workflow = "b0000000-0000-4000-8000-000000000001"
export const parameter = "9e000000-0000-4000-8000-000000000001"
export const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString()

export type Item = Record<string, unknown> & { uuid: string; kind: string; condition: string; device_uuid: string | null; acknowledged_at: string | null; mine?: boolean; may_acknowledge?: boolean }
const shared = {
  severity: "warning", condition: "active", cleared_at: null, acknowledged_at: null, acknowledged_by: null, acknowledged_by_name: null,
  assignee: null, assigned_at: null, execution_stopped_reason: null, stopped_reason: null, muted: false, held: false, held_count: 0,
  site: { uuid: "s1", name: "North plant", timezone: "UTC" }, place: null, episode: 1,
}
export const trigger = {
  readings: [{ device_uuid: device(1), parameter_uuid: parameter, name: "Temperature", unit: "°C" }],
  condition: { kind: "compare", operator: "gt", value: 5 }, sustained_seconds: null, window: null,
}
export const warm = (number: number, room: string, extra: Record<string, unknown> = {}): Item => ({
  ...shared, uuid: id(number), kind: "workflow", severity: "critical", workflow_uuid: workflow, workflow_name: "Too warm", operation_uuid: id(900 + number),
  device_uuid: device(number), device_name: room, devices: [{ uuid: device(number), name: room }], devices_total: 1,
  place: { uuid: "p1", name: "Cold store", path: "North plant / Cold store" }, activated_at: ago(11), trigger, ...extra,
}) as Item
export const quiet = (number: number, kind: string, name: string, extra: Record<string, unknown> = {}): Item => ({
  ...shared, uuid: id(number), kind, workflow_uuid: null, workflow_name: null, operation_uuid: null, device_uuid: kind === "device_offline" ? device(number) : null,
  device_name: kind === "device_offline" ? name : null, subject: { type: kind === "gateway_offline" ? "gateway" : "device", uuid: device(number), name },
  devices: [{ uuid: device(number), name }], devices_total: 1, activated_at: ago(40), offline_since: ago(42), last_seen_at: ago(45), last_observed_at: null,
  cause: "missed_check_in", threshold_seconds: 1020, threshold_automatic: true, reporting_interval_seconds: 240, poll_interval_seconds: null, grace_seconds: 120, ...extra,
}) as Item

export const plant = (): Item[] => [
  warm(1, "Cold room 2", { mine: true, place: { uuid: "p1", name: "Cold store", path: "North plant / Cold store" } }),
  quiet(2, "device_offline", "Loading dock sensor", { mine: true }),
  quiet(3, "gateway_offline", "Yard gateway", {
    devices: Array.from({ length: 14 }, (_, index) => ({ uuid: device(100 + index), name: `Meter ${index + 1}` })), devices_total: 14,
  }),
  warm(4, "Cold room 4", { mine: true, acknowledged_at: ago(3), acknowledged_by: 2, acknowledged_by_name: "Maya", assignee: { id: 2, name: "Maya" }, assigned_at: ago(3) }),
  warm(5, "Cold room 2", { device_uuid: device(1), condition: "cleared", activated_at: ago(300), cleared_at: ago(289) }),
]

export type Options = { alerts?: Item[]; manage?: boolean; readings?: boolean; assistant?: boolean; told?: number; overview?: Record<string, unknown>; dashboards?: Record<string, unknown>[]; capabilities?: Record<string, unknown> }
export async function setup(page: Page, { alerts = plant(), manage = true, readings = true, assistant = true, told = 3, overview = {}, dashboards, capabilities: more = {} }: Options = {}) {
  const state = {
    alerts: alerts.map((alert) => ({ may_acknowledge: manage, ...alert })), acknowledgements: [] as Record<string, unknown>[], read: [] as Record<string, unknown>[], lists: 0, value: 8.44,
    /** Held until called, or refused with this status. */
    hold: null as Promise<void> | null, refuse: 0,
    /** Paths under the organization that answer 500. */
    failing: [] as string[],
    errors: [] as string[],
    /** What the account has besides, such as an administrator who looks at it as this person. */
    person: {} as Record<string, unknown>,
  }
  page.on("pageerror", (error) => state.errors.push(error.message))
  const capabilities = { devices: { view: true, manage, activate: manage, connections: false, command: false }, dashboards: { view: true }, ...more }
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
    if (state.failing.includes(path)) return json({ message: "Something went wrong on our side." }, 500)
    const waiting = state.alerts.filter((alert) => alert.mine && alert.condition === "active" && !alert.acknowledged_at).length
    const summary = { unread: 1, newest_unread_activation_id: null, waiting }
    if (url.pathname === "/api/v1/me")
      return json({ data: { id: 1, name: "Sam", email: "sam@example.test", email_verified_at: "2026-01-01", is_super_admin: false, capabilities: { platform_administration: false }, organizations: [context], ...state.person } })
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
      if (query.get("sort") === "-severity") {
        const rank = (item: Item) => ["critical", "warning", "info"].indexOf(String(item.severity))
        rows.sort((a, b) => rank(a) - rank(b) || String(b.activated_at).localeCompare(String(a.activated_at)))
      }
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
    if (path === "/overview") {
      const active = state.alerts.filter((alert) => alert.condition === "active")
      return json({
        data: {
          devices: { active: 318, online: 312, offline: 6, unknown: 0, registered: 0, deactivated: 0, silent: 0 },
          alerts: { active: active.length, active_unacknowledged: active.filter((alert) => !alert.acknowledged_at).length, unacknowledged: 0, last_24_hours: 0, latest_active: [] },
          automations: { applied: 11 }, discovery: { pending: 0 }, commands: { uncertain: 0, recent: [] }, ...overview,
        },
      })
    }
    if (path === "/dashboards") return json({ data: dashboards ?? [{ uuid: "f1", name: "Cold chain", widgets: [{ config: { sources: [{ device_uuid: device(1) }] } }] }] })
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

export const settled = (page: Page) =>
  page.waitForFunction(() => document.getAnimations().every((animation) => animation.playState !== "running" || animation.effect?.getTiming().iterations === Infinity))
export async function accessible(page: Page) {
  await settled(page)
  const { violations } = await new AxeBuilder({ page }).analyze()
  expect(violations.filter((found) => found.impact === "serious" || found.impact === "critical").map((found) => `${found.id}: ${found.nodes.map((node) => node.target).join(", ")}`)).toEqual([])
}
