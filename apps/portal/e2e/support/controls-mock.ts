import type { Page } from "@playwright/test"

/**
 * One device with every kind of control, against a mocked API: a sent value waits for
 * the device, which then reports it (or not, by `outcome`). Nothing here reaches a device.
 */
export const org = "08b842d4-dbe9-44b7-a82f-8409bf31401a"
export const deviceId = "31111111-1111-4111-8111-111111111111"
const configuration = "34444444-4444-4444-8444-444444444444"
const id = (n: number) => `b0000000-0000-4000-8000-0000000000${String(n).padStart(2, "0")}`

const allowed = (values: unknown[]) => ({ engine: "json_logic", diagnostic_code: "x", message: "x", rule: { in: [{ var: "value" }, values] } })
const between = (min: number, max: number) => ({
  engine: "json_logic",
  diagnostic_code: "x",
  message: "x",
  rule: { and: [{ ">=": [{ var: "value" }, min] }, { "<=": [{ var: "value" }, max] }] },
})
const parameter = (n: number, key: string, label: string, data_type: string, extra: Record<string, unknown> = {}) => ({
  uuid: id(n), key, label, data_type, kind: "state", unit: null, format: null, counter: null, display: null, validation: null,
  reports_state: true, accepts_command: true, reporting: { stale_after_seconds: 30 }, ...extra,
})

export const LONG_LABEL = "Supply air temperature setpoint for the second floor meeting rooms, north side"
export const parameters = {
  power: parameter(1, "power", "Power", "boolean"),
  brightness: parameter(2, "brightness", "Brightness", "integer", { unit: "%", display: { widget: "slider", step: 1 }, validation: between(0, 100) }),
  setpoint: parameter(3, "setpoint", "Target temperature", "number", { unit: "°C", display: { step: 0.5 }, validation: between(16, 28) }),
  interval: parameter(4, "interval", "Reporting interval", "integer", { unit: "s" }),
  mode: parameter(5, "mode", "Mode", "enum", { validation: allowed(["solid", "blink", "strobe"]) }),
  scene: parameter(6, "scene", "Scene", "enum", {
    validation: allowed(["Daylight", "Reading", "Evening", "Night", "Cleaning", "Presentation", "Emergency", "Party", "Off hours"]),
  }),
  color: parameter(7, "color", "Color", "string", { format: "hex_color", display: { widget: "color" } }),
  message: parameter(8, "message", "Display message", "string"),
  program: parameter(9, "program", "Program", "enum"),
}
export type ControlKey = keyof typeof parameters
type Parameter = (typeof parameters)[ControlKey]

export const reported: Record<ControlKey, unknown> = {
  power: true, brightness: 64, setpoint: 21.5, interval: 60, mode: "solid", scene: "Evening", color: "#2F80ED", message: "Meeting in progress", program: "A",
}

export type ControlsMock = {
  online: boolean
  /** What becomes of the next command. `null` leaves it waiting. */
  outcome: "observed" | "failed" | "timed_out" | "uncertain" | null
  delay: number
  state: Record<string, unknown>
  sent: Array<{ parameter_uuid: string; value: unknown }>
  commands: Array<Record<string, unknown>>
  errors: string[]
}

export async function mockControls(
  page: Page,
  {
    allowed: mayCommand = true,
    keys = Object.keys(parameters) as ControlKey[],
    labels = {},
    columns,
    height = 40,
    width = 12,
  }: { allowed?: boolean; keys?: ControlKey[]; labels?: Partial<Record<ControlKey, string>>; columns?: string; height?: number; width?: number } = {},
) {
  const mock: ControlsMock = { online: true, outcome: "observed", delay: 1200, state: { ...reported }, sent: [], commands: [], errors: [] }
  page.on("pageerror", (error) => mock.errors.push(error.message))
  const shown: Parameter[] = keys.map((key) => ({ ...parameters[key], label: labels[key] ?? parameters[key].label }))
  const profile = {
    schema_version: "device-profile.v2",
    profile: { uuid: id(99), code: "demo-lamp", name: "Demo lamp", category: "lighting", revision: 1 },
    parameters: shown,
    calculations: [],
    alarm_templates: [],
  }
  const now = () => new Date().toISOString()
  const dashboard = {
    uuid: "controls", name: "Meeting room", revision: 1, created_at: now(), updated_at: now(),
    defaults: { range: { mode: "relative", preset: "6h" }, timezone: "browser", refresh: 0 },
    widgets: [
      {
        id: "controls", schema_version: 2, type: "controls", title: "Meeting room lamp", description: "",
        config: {
          ...(columns ? { columns } : {}),
          sources: shown.map((p) => ({
            device_uuid: deviceId, parameter_uuid: p.uuid, device_name: "Lamp 1", label: p.label, data_type: p.data_type, unit: p.unit,
            precision: null, color: "#2563eb", base: { label: "Current", color: "#64748b" }, thresholds: [],
          })),
        },
      },
    ],
    layouts: { lg: [{ i: "controls", x: 0, y: 0, w: width, h: height }] },
  }
  const organization = { uuid: org, name: "Acme", slug: "acme", capabilities: { devices: { view: true, manage: true, command: mayCommand }, automation: { view: true, manage: true, activate: true } } }
  await page.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname
    const json = (data: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) })
    if (path.endsWith("/context")) return json({ data: organization })
    if (path === "/api/v1/me")
      return json({ data: { id: 1, name: "Operator", email: "operator@example.test", email_verified_at: "2026-01-01", capabilities: { platform_administration: false }, organizations: [organization] } })
    if (path.endsWith("/dashboards")) return json({ data: [dashboard] })
    if (path.endsWith("/dashboards/controls")) return json({ data: dashboard })
    if (path.endsWith("/commands/send")) {
      const request = route.request().postDataJSON()
      mock.sent.push({ parameter_uuid: request.parameter_uuid, value: request.value })
      const command: Record<string, unknown> = {
        ...request, uuid: `command-${mock.sent.length}`, actor_name: "Operator", application: null, status: "pending", created_at: now(), confirmed_at: now(),
        completed_at: null, expires_at: new Date(Date.now() + 30000).toISOString(), diagnostic: null, reason: null, origin: null,
      }
      mock.commands.unshift(command)
      await json({ data: command }, 201)
      const outcome = mock.outcome
      if (outcome)
        setTimeout(() => {
          command.status = outcome
          if (outcome === "observed") mock.state[shown.find((p) => p.uuid === request.parameter_uuid)!.key] = request.value
        }, mock.delay)
      return
    }
    if (path.endsWith("/commands")) return json({ data: mock.commands })
    if (path.endsWith("/measurements/latest"))
      return json({
        configuration_uuid: configuration,
        presence: mock.online ? "online" : "offline",
        data: shown
          .filter((p) => mock.state[p.key] !== undefined)
          .map((p) => ({
            parameter_uuid: p.uuid, key: p.key, label: p.label, data_type: p.data_type, unit: p.unit, value: mock.state[p.key],
            quality: mock.online ? "good" : "stale", received_at: now(), observed_at: now(), historical: false,
          })),
      })
    if (path.endsWith("/devices")) return json({ data: [{ uuid: deviceId, name: "Lamp 1" }], meta: { current_page: 1, last_page: 1, total: 1 } })
    if (path.endsWith(`/devices/${deviceId}`))
      return json({
        data: {
          uuid: deviceId, code: "lamp-1", name: "Lamp 1", lifecycle: "active", deployment_status: "applied", deployment_generation: 1, state_revision: 1,
          presence: mock.online ? "online" : "offline", applied_configuration_uuid: configuration,
          configurations: [
            {
              uuid: configuration, revision: 1,
              definition: { profile_canonical_json: JSON.stringify(profile), mappings: shown.map((p) => ({ parameter_uuid: p.uuid, metric: p.label, command_metric: p.label })) },
            },
          ],
        },
      })
    return json({ data: [] })
  })
  return mock
}

/** A command already in the log, as after a reload: for the waiting and failed states. */
export function pastCommand(key: ControlKey, value: unknown, status: string, diagnostic: string | null = null) {
  return {
    uuid: `past-${key}`, configuration_uuid: configuration, parameter_uuid: parameters[key].uuid, value, status, diagnostic, actor_name: "Operator",
    application: null, created_at: new Date().toISOString(), confirmed_at: new Date().toISOString(), completed_at: null, expires_at: null, reason: null, origin: null,
  }
}
