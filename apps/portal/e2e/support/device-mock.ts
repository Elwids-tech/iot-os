import type { Page } from "@playwright/test"
import { ago, device, org, parameter as watched, setup, type Options } from "./alerts-mock"
import { parameters as writable, reported, type ControlKey } from "./controls-mock"

/* One device of that organization, for the phone tests of its page (spec 056). */

export const meter = device(1)
export const devicePath = `/organizations/${org}/devices/${meter}`
const configuration = "c0000000-0000-4000-8000-000000000001"
const uuid = (number: number) => `9e000000-0000-4000-8000-${String(number).padStart(12, "0")}`

type Parameter = { uuid: string; key: string; label: string; data_type: string; unit: string | null; value: unknown } & Record<string, unknown>
/** What it measures. The first is the one an alert of `alerts-mock` watches. */
export const measures = (count: number): Parameter[] =>
  [
    ["temperature", "Temperature", "number", "°C", 8.44],
    ["door_open", "Door open", "boolean", null, false],
    ["humidity", "Humidity", "number", "%", 71.26],
    ...Array.from({ length: 40 }, (_, index) => [`probe_${index + 1}`, `Probe ${index + 1}`, "number", "°C", 3 + index / 10]),
  ]
    .slice(0, count)
    .map(([key, label, data_type, unit, value], index) => ({
      uuid: index ? uuid(100 + index) : watched, key, label, data_type, unit, value, kind: "measurement", display: data_type === "number" ? { precision: 1 } : null,
      reporting: { stale_after_seconds: 120 }, reports_state: false, accepts_command: false, validation: null, format: null, counter: null,
    })) as Parameter[]

type DeviceOptions = Options & { count?: number; controls?: ControlKey[]; command?: boolean; device?: Record<string, unknown>; read?: (one: Parameter) => Record<string, unknown> | null }

export async function setupDevice(page: Page, { count = 6, controls = [], command = true, device: extra = {}, read = () => ({}), ...options }: DeviceOptions = {}) {
  const state = {
    ...(await setup(page, {
      alerts: [],
      ...options,
      capabilities: { devices: { view: true, manage: options.manage ?? true, activate: options.manage ?? true, connections: false, move: false, command }, thresholds: { manage: options.manage ?? true }, ...options.capabilities },
    })),
    /** False once the runtime does not answer. */
    available: true,
    online: true,
    /** What becomes of the next command; `null` leaves it waiting. */
    outcome: "observed" as string | null,
    sent: [] as { parameter_uuid: string; value: unknown }[],
    commands: [] as Record<string, unknown>[],
    values: { ...reported } as Record<string, unknown>,
    /** The thresholds in effect, and the parameters whose history was asked for. */
    thresholds: [] as Record<string, unknown>[],
    history: [] as string[],
  }
  const measured = measures(count)
  const settable = controls.map((key) => writable[key] as unknown as Parameter)
  const parameters = [...measured, ...settable]
  const profile = { schema_version: "device-profile.v2", profile: { uuid: "pr1", code: "cold-room", name: "Cold room sensor", category: "sensor", revision: 1 }, parameters, calculations: [], alarm_templates: [] }
  const answer = () => ({
    uuid: meter, code: "cold-room-2", name: "Cold room 2", serial_number: null, description: null, lifecycle: "active", presence: state.online ? "online" : "offline", deployment_status: "applied",
    draft_revision: 1, draft: null, draft_artifact: null, deployment_generation: 1, state_revision: 1, desired_configuration_uuid: null, applied_configuration_uuid: configuration, last_applied_configuration_uuid: configuration,
    operation: null, diagnostic: null, last_seen_at: ago(0), candidate: null, profile: { uuid: "pr1", name: "Cold room sensor", revision: 1 }, installations: [], tags: [], link: null, offline_alert: null, retention: { days: 90, cutoff: ago(60 * 24 * 90) },
    site: { uuid: "s1", name: "North plant", timezone: "UTC" }, entity: { uuid: "p1", name: "Cold store", path: "North plant/Cold store" },
    configurations: [{ uuid: configuration, revision: 3, created_at: ago(9000), definition: { source: { candidate_uuid: "source" }, profile_canonical_json: JSON.stringify(profile), mappings: parameters.map((one) => ({ parameter_uuid: one.uuid, metric: one.label, command_metric: one.accepts_command ? one.label : null })) } }],
    ...extra,
  })
  const latest = () =>
    parameters.flatMap((one) => {
      const more = read(one)
      return more === null
        ? []
        : [{ parameter_uuid: one.uuid, key: one.key, label: one.label, data_type: one.data_type, unit: one.unit, value: one.accepts_command ? state.values[one.key] : one.value, quality: state.online ? "good" : "stale", diagnostic: null, observed_at: ago(0.1), received_at: ago(0.1), historical: false, ...more }]
    })
  await page.route(`**/api/v1/organizations/${org}/{device-readings?*,thresholds/**,thresholds?*,entities?*,devices/${meter},devices/${meter}/**}`, async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const json = (data: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) })
    const path = url.pathname.split(`/organizations/${org}`)[1].replace(`/devices/${meter}`, "")
    if (path === "") return json({ data: answer() })
    if (path === "/device-readings") {
      const alert = state.alerts.find((one) => one.kind === "workflow" && one.condition === "active" && one.device_uuid === meter)
      const main = latest()[0]
      return json({ data: [{ device_uuid: meter, reading: state.available && main ? { ...main, precision: 1, uncertain: false, source_bad: false } : null, alert: alert ? { uuid: alert.uuid, severity: alert.severity } : null }], meta: { readings_available: state.available } })
    }
    if (path === "/thresholds/effective") return json({ data: [{ device_uuid: meter, thresholds: state.thresholds }] })
    if (path === "/thresholds") return json({ data: [] })
    if (path === "/measurements/latest")
      return state.available ? json({ configuration_uuid: configuration, presence: state.online ? "online" : "offline", data: latest() }) : json({ message: "The device runtime is unavailable." }, 503)
    if (path === "/measurements/history") {
      const one = parameters.find((other) => other.uuid === url.searchParams.get("parameter_uuid"))!
      state.history.push(one.label)
      const numeric = one.data_type === "number"
      return json({ data: [{ configuration_uuid: configuration, unit: one.unit, data_type: one.data_type, points: Array.from({ length: 60 }, (_, index) => ({ at: ago((60 - index) * 6), value: numeric ? Number(one.value) - 1.5 + Math.sin(index / 6) / 3 + (index > 48 ? (index - 48) / 9 : 0) : one.value, count: 1 })) }] })
    }
    if (path === "/measurements/records")
      return json({ data: [], meta: { from: url.searchParams.get("from"), to: url.searchParams.get("to"), limit: 500, page_size: 50, returned: 0, consumed: 0, next_cursor: null, has_more: false, limit_reached: false } })
    if (path === "/commands/send") {
      const body = request.postDataJSON()
      state.sent.push({ parameter_uuid: body.parameter_uuid, value: body.value })
      const sent: Record<string, unknown> = { ...body, uuid: `command-${state.sent.length}`, actor_name: "Sam", application: null, status: "pending", created_at: ago(0), confirmed_at: ago(0), completed_at: null, expires_at: ago(-0.5), diagnostic: null, reason: null, origin: null }
      state.commands.unshift(sent)
      await json({ data: sent }, 201)
      const { outcome } = state
      if (outcome)
        setTimeout(() => {
          sent.status = outcome
          if (outcome === "observed") state.values[settable.find((one) => one.uuid === body.parameter_uuid)!.key] = body.value
        }, 1200)
      return
    }
    if (path === "/commands") return json({ data: state.commands })
    if (path === "/onboarding" || path === "/connectivity") return json({ data: null })
    return route.fallback()
  })
  return state
}
