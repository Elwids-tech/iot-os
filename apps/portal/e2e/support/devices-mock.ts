import type { Page } from "@playwright/test"
import { ago, device as uuid, org, parameter, setup, type Options } from "./alerts-mock"

/* The same organization with devices and their main readings, for the phone tests (spec 056). */

export const devicesPath = `/organizations/${org}/devices`
type Row = Record<string, unknown> & { uuid: string; name: string; code: string; lifecycle: string; presence: string; last_seen_at: string | null }
type Reading = Record<string, unknown> | null

export const row = (number: number, name: string, extra: Record<string, unknown> = {}): Row => ({
  uuid: uuid(number), code: `dev-${number}`, name, serial_number: null, description: null, lifecycle: "active", presence: "online", deployment_status: "applied",
  draft_revision: 1, deployment_generation: 1, desired_configuration_uuid: null, applied_configuration_uuid: "c1", last_applied_configuration_uuid: "c1", state_revision: 1,
  operation: null, diagnostic: null, last_seen_at: ago(0), candidate: null, profile: { uuid: "pr1", name: "Room sensor", revision: 1 },
  site: { uuid: "s1", name: "North plant", timezone: "UTC" }, entity: { uuid: "p1", name: "Cold store", path: "North plant / Cold store" }, tags: [], offline_alert: null, ...extra,
}) as Row
export const reads = (value: unknown, extra: Record<string, unknown> = {}): Reading => ({
  parameter_uuid: parameter, key: "temperature", label: "Temperature", unit: "°C", data_type: "number", precision: 1, value, quality: "good", uncertain: false, source_bad: false,
  observed_at: ago(0.2), received_at: ago(0.2), ...extra,
})
export type Listed = { row: Row; reading?: Reading; alert?: { uuid: string; severity: string } }

/** Each state a row can be in, in the order of the data model. */
export const everyState = (): Listed[] => [
  { row: row(1, "Cold room 2"), reading: reads(8.44), alert: { uuid: "a1", severity: "critical" } },
  { row: row(2, "Compressor 3", { presence: "offline", last_seen_at: ago(45), offline_alert: { uuid: "a2", kind: "device_offline", cause: "missed_check_in", since: ago(42), subject: null } }), reading: reads(61) },
  { row: row(3, "Air handler 1"), reading: reads(21.4) },
  { row: row(4, "Tank 2 level"), reading: reads(61, { unit: "%", precision: 0, quality: "stale", observed_at: ago(185) }) },
  { row: row(5, "Flow meter 4"), reading: reads(11.2, { unit: "l/s", quality: "uncertain", uncertain: true }) },
  { row: row(6, "Boiler 2"), reading: reads(null, { quality: "invalid", source_bad: true, observed_at: ago(125) }) },
  { row: row(7, "Dock door 3"), reading: reads(true, { label: "Door open", unit: null, data_type: "boolean", precision: null }) },
  { row: row(8, "Sensor 91", { presence: "unseen", last_seen_at: null }), reading: null },
  { row: row(9, "Water meter 9", { lifecycle: "registered", deployment_status: "idle", presence: "unseen", last_seen_at: null, entity: null, site: null }) },
]
/** `count` rooms that read well, for lists longer than a page. */
export const rooms = (count: number): Listed[] =>
  Array.from({ length: count }, (_, index) => ({ row: row(200 + index, `Room ${String(index + 1).padStart(3, "0")}`), reading: reads(3 + index / 10) }))

export async function setupDevices(page: Page, { devices = everyState(), waiting = 0, ...options }: Options & { devices?: Listed[]; waiting?: number } = {}) {
  const state = {
    ...(await setup(page, options)),
    devices,
    /** False once the runtime does not answer. */
    available: true,
    /** Held until resolved. */
    readingsHeld: null as Promise<void> | null,
    /** The devices each request for readings named. */
    asked: [] as string[][],
    /** The queries of the list itself. */
    listed: [] as string[],
  }
  const status = (one: Row) => (one.lifecycle === "registered" ? "unconfigured" : one.presence)
  await page.route(`**/api/v1/organizations/${org}/{devices,device-readings,discovery-candidates,device-profiles,entities}?*`, async (route) => {
    const url = new URL(route.request().url())
    const query = url.searchParams
    const json = (data: unknown, code = 200) => route.fulfill({ status: code, contentType: "application/json", body: JSON.stringify(data) })
    const path = url.pathname.split("/").at(-1)
    const empty = { data: [], meta: { current_page: 1, last_page: 1, per_page: 25, total: 0 } }
    if (path === "discovery-candidates") return json({ ...empty, meta: { ...empty.meta, total: waiting } })
    if (path === "device-profiles") return json({ ...empty, data: [{ uuid: "pr1", name: "Room sensor" }] })
    if (path === "entities") return json({ ...empty, data: [{ uuid: "s1", name: "North plant", path: "North plant" }], meta: { ...empty.meta, total: 1 } })
    if (path === "device-readings") {
      const uuids = query.getAll("devices[]")
      state.asked.push(uuids)
      await state.readingsHeld
      return json({
        data: uuids.map((one) => {
          const known = state.devices.find(({ row }) => row.uuid === one)
          return { device_uuid: one, reading: state.available ? (known?.reading ?? null) : null, alert: known?.alert ?? null }
        }),
        meta: { readings_available: state.available },
      })
    }
    const size = Number(query.get("per_page") ?? 25)
    const at = Number(query.get("page") ?? 1)
    if (size > 1) state.listed.push(url.search)
    const wanted = query.getAll("status[]")
    const rows = state.devices
      .map(({ row }) => row)
      .filter((one) => (query.get("lifecycle") === "archived" ? one.lifecycle === "archived" : one.lifecycle !== "archived"))
      .filter((one) => !wanted.length || wanted.includes(status(one)))
      .filter((one) => `${one.name} ${one.code}`.toLowerCase().includes((query.get("search") ?? "").toLowerCase()))
    if (query.get("sort") === "-name") rows.reverse()
    return json({ data: rows.slice((at - 1) * size, at * size), meta: { current_page: at, last_page: Math.max(1, Math.ceil(rows.length / size)), per_page: size, total: rows.length, sort: query.get("sort") ?? "name" } })
  })
  return state
}
