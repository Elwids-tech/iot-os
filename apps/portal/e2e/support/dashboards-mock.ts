import type { Page } from "@playwright/test"
import { ago, device, org, type Options } from "./alerts-mock"
import { parameters as writable } from "./controls-mock"
import { measures, meter, setupDevice } from "./device-mock"
import { mockMapTiles } from "./map-tiles"

/* Dashboards of that organization, for the phone tests of Dashboards (spec 056). */

export const dashboardsPath = `/organizations/${org}/dashboards`
export const kindsPath = `${dashboardsPath}/kinds`

type Widget = { id: string; type: string; title: string; config: Record<string, unknown> } & Record<string, unknown>
type Board = Record<string, unknown> & { uuid: string; name: string; starred: boolean; widgets: Widget[] }

const [temperature, door, humidity] = measures(3)
const source = (one: { uuid: string; label: string; unit: string | null; data_type: string }, extra: object = {}) => ({
  device_uuid: meter, parameter_uuid: one.uuid, device_name: "Cold room 2", label: one.label, unit: one.unit, data_type: one.data_type, precision: one.data_type === "number" ? 1 : null, color: "#199e70", base: { label: "Normal", color: "#64748b" }, thresholds: one.data_type === "number" ? [{ value: 5, label: "Too warm", color: "#d97706" }] : [], ...extra,
})
const counter = { uuid: temperature.uuid, label: "Energy", unit: "kWh", data_type: "number" }
const widget = (id: string, type: string, title: string, config: Record<string, unknown>): Widget => ({ id, type, title, description: "", schema_version: 2, config: { sources: [], ...config } })

/** One of every kind of panel, in the order a computer draws them, with its place there: x, y, w, h. */
const kinds: [Widget, number, number, number, number][] = [
  [widget("gauge-1", "gauge", "Cold room 1", { sources: [source(temperature)], min: 0, max: 12 }), 0, 0, 3, 8],
  [widget("gauge-2", "gauge", "Cold room 2", { sources: [source(temperature)], min: 0, max: 12 }), 3, 0, 3, 8],
  [widget("stat-1", "status", "Humidity", { sources: [source(humidity)] }), 6, 0, 3, 8],
  [widget("chart", "timeseries", "Temperature", { sources: [source(temperature)] }), 0, 8, 12, 12],
  [widget("stat-2", "status", "Door", { sources: [source(door)] }), 0, 20, 3, 8],
  [widget("stat-3", "status", "Warmest room", { sources: [source(temperature)] }), 3, 20, 3, 8],
  [widget("rows", "status", "Cold store", { layout: "rows", sources: [source(temperature), source(humidity)] }), 6, 20, 6, 8],
  [widget("several", "status", "Two figures", { sources: [source(temperature), source(humidity)] }), 0, 28, 6, 8],
  [widget("states", "state_history", "Door, last 6 hours", { sources: [source(door)] }), 6, 28, 6, 12],
  [widget("usage", "consumption", "Energy", { sources: [source(counter)], period: "7d", bucket: "auto" }), 0, 40, 6, 14],
  [widget("table", "table", "Readings", { sources: [source(temperature), source(humidity), source(door)] }), 6, 40, 6, 14],
  [widget("controls", "controls", "Controls", { sources: [source({ ...writable.power, unit: null }), source({ ...writable.setpoint, unit: "°C" })] }), 0, 54, 6, 12],
  [widget("colors", "color_history", "Light color", { sources: [source({ ...writable.color, unit: null })] }), 6, 54, 6, 8],
  [widget("health", "device_health", "Devices", { devices: [{ device_uuid: meter, device_name: "Cold room 2" }] }), 0, 66, 6, 8],
  [widget("alerts", "alerts", "Alerts", {}), 6, 66, 6, 12],
  [widget("map", "location", "Trucks", { location_device_uuids: [device(1)], geofence_uuid: "fence", show_trails: false, trail_window: "24h" }), 0, 78, 12, 20],
  [widget("notes", "text", "When a room is warm", { text: "Close the door, then call the plant room." }), 0, 98, 12, 6],
]
export const kindIds = kinds.map(([one]) => one.id)

const board = (uuid: string, name: string, extra: Partial<Board> = {}): Board => ({
  uuid, name, widgets: [], layouts: {}, defaults: { range: { mode: "relative", preset: "6h" }, timezone: "utc", refresh: 0 }, revision: 1, tags: [], folder: null, starred: false,
  last_viewed_at: null, created_by: 1, created_by_name: "Sam", updated_by_name: null, created_at: ago(99999), updated_at: ago(5000), access: "organization", abilities: { edit: true, share: true, delete: true }, archived_at: null, ...extra,
})
export const boards = (): Board[] => [
  board("energy", "Energy by line", { folder: "Energy", last_viewed_at: ago(120) }),
  board("kinds", "Cold chain", { starred: true, folder: "Cold store", last_viewed_at: ago(600), widgets: kinds.map(([one]) => structuredClone(one)), layouts: { lg: kinds.map(([{ id }, x, y, w, h]) => ({ i: id, x, y, w, h })) } }),
  board("plant", "Plant overview, both halls and the yard with every pump, compressor and cooling tower", { starred: true, last_viewed_at: ago(1500) }),
  board("office", "Office air", { access: "restricted" }),
  board("old", "Line 2 in 2025", { archived_at: ago(9000), last_viewed_at: ago(90000) }),
]

export async function setupDashboards(page: Page, { boards: list = boards(), create = true, ...options }: Options & { boards?: Board[]; create?: boolean } = {}) {
  const state = {
    ...(await setupDevice(page, { count: 3, controls: ["power", "setpoint", "color"], ...options, capabilities: { dashboards: { view: true, create, manage: create }, ...options.capabilities } })),
    boards: list,
    /** Every change that was asked for: method and path. */
    changes: [] as string[],
  }
  await mockMapTiles(page)
  await page.route(`**/api/v1/organizations/${org}/{dashboards,dashboards?*,dashboards/**,devices/${meter}/measurements/increase?*,devices/${meter}/measurements/state-history?*,workflow-dashboards/**,location-map/**,geofences*}`, async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const json = (data: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) })
    const path = url.pathname.split(`/organizations/${org}`)[1]
    const window = { from: url.searchParams.get("from")!, to: url.searchParams.get("to")! }
    if (path.endsWith("/increase"))
      return json({ data: { ...window, bucket: url.searchParams.get("bucket"), timezone: "UTC", unit: "kWh", points: [410, 388, 402, 395, 440, 212, 198].map((increase, day) => ({ at: new Date(Date.parse(window.from) + day * 86_400_000 + 43_200_000).toISOString(), increase, samples: 96, resets: 0, partial: day === 6 })) } })
    if (path.endsWith("/state-history")) {
      const color = url.searchParams.get("parameter_uuid") === writable.color.uuid
      const [from, to] = [Date.parse(window.from), Date.parse(window.to)]
      const at = (share: number) => new Date(from + (to - from) * share).toISOString()
      const parts = [[0, 0.3], [0.3, 0.5], [0.5, 1]].map(([a, b], index) => ({ from: at(a), to: at(b), value: color ? ["#22C55E", "#F59E0B", "#22C55E"][index] : index === 1, known: true, data_type: color ? "string" : "boolean", configuration_uuid: "c0000000-0000-4000-8000-000000000001" }))
      const length = (to - from) / 10
      return json({ data: { ...window, sampled: false, timeline: parts, durations: color ? [] : [{ value: false, known: true, data_type: "boolean", duration_ms: length * 8, percentage: 80 }, { value: true, known: true, data_type: "boolean", duration_ms: length * 2, percentage: 20 }] } })
    }
    if (path === "/location-map/query")
      return json({ data: {
        schema_version: "location-map.v1", trail_window: "24h",
        geofence: { uuid: "fence", name: "Yard", revision: 1, geometry: { type: "Polygon", coordinates: [[[-114.01, 50.99], [-113.99, 50.99], [-113.99, 51.01], [-114.01, 51.01], [-114.01, 50.99]]] } },
        devices: [{ device_uuid: meter, device_name: "Truck 1", binding_uuid: "b1", condition: "inside", wandering: false, active_alert: null, deployment_status: "applied", latest: { point: { longitude: -114, latitude: 51, accuracy_metres: 5 }, live_eligible: true, received_at: ago(0), observed_at: ago(0), reason: "eligible" }, trail: { sampled: false, segments: [] } }],
      } })
    if (!path.startsWith("/dashboards")) return json({ data: [] })
    if (request.method() !== "GET") state.changes.push(`${request.method()} ${path}`)
    if (path === "/dashboards") {
      const which = url.searchParams.get("archived")
      return json({ data: state.boards.filter((one) => which === "include" || !one.archived_at) })
    }
    const [, , uuid, action] = path.split("/")
    const found = state.boards.find((one) => one.uuid === uuid)
    if (!found) return json({ message: "Not found" }, 404)
    if (action === "star") found.starred = request.method() === "PUT" || request.method() === "POST" ? (request.postDataJSON()?.starred ?? true) : false
    if (action === "archive") found.archived_at = ago(0)
    if (action === "restore") found.archived_at = null
    if (action === "access") return json({ data: { owner: { id: 1, name: "Sam" }, access: found.access, shares: [] } })
    return json({ data: action && !["star", "archive", "restore"].includes(action) ? [] : found })
  })
  return state
}
