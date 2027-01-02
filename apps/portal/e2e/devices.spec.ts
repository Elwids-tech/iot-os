import { test, expect, type Locator, type Page } from "@playwright/test"
import AxeBuilder from "@axe-core/playwright"
import { mockAssistant, openAssistant } from "./assistant-mock"
import { mockMapTiles } from "./support/map-tiles"
import profile from "../../../contracts/definitions/device-profiles/three-phase-energy-meter.v1.json" with { type: "json" }
import gpsProfile from "../../../contracts/definitions/device-profiles/gps-tracker.v1.json" with { type: "json" }

const org = "08b842d4-dbe9-44b7-a82f-8409bf31401a"
const meterId = "11111111-1111-4111-8111-111111111111"
const idleId = "22222222-2222-4222-8222-222222222222"
const configuration = "44444444-4444-4444-8444-444444444444"
const profileId = "55555555-5555-4555-8555-555555555555"
const gatewayId = "66666666-6666-4666-8666-666666666666"
const dashboardId = "77777777-7777-4777-8777-777777777777"
const base = `/organizations/${org}`
const ago = (seconds: number) => new Date(Date.now() - seconds * 1000).toISOString()

const gateway = {
  uuid: gatewayId,
  name: "Simulator gateway",
  edge_node_id: "simulator-edge",
  connection_uuid: "88888888-8888-4888-8888-888888888888",
  group_id: "simulator-group",
  presence: "online",
  last_seen_at: ago(3),
  sources_count: 1,
}
const candidate = {
  uuid: "99999999-9999-4999-8999-999999999999",
  assigned_device_uuid: meterId,
  source_device_id: "meter",
  status: "approved",
  presence: "online",
  session_id: null,
  birth_revision: 2,
  metrics: [{ name: "Voltage L1", datatype: "Double", value: 230 }],
  last_seen_at: ago(3),
  gateway,
}
const values: Record<string, number> = {
  "voltage.l1": 230.04,
  "voltage.l2": 231,
  "voltage.l3": 229.2,
  "energy.imported": 100.2631,
  "energy.exported": 5.013,
  "voltage.average": 230.08,
}
const meter = {
  uuid: meterId,
  code: "sim-energy-meter",
  name: "Energy Meter Simulator",
  serial_number: null,
  description: null,
  lifecycle: "active",
  presence: "online",
  deployment_status: "applied",
  draft_revision: 3,
  deployment_generation: 1,
  state_revision: 1,
  desired_configuration_uuid: configuration,
  applied_configuration_uuid: configuration,
  last_applied_configuration_uuid: configuration,
  diagnostic: null,
  last_seen_at: ago(3),
  operation: null,
  candidate,
  profile: { uuid: profileId, name: "Three-phase Energy Meter", revision: 1 },
}
const idle = {
  ...meter,
  uuid: idleId,
  code: "testing-d1",
  name: "D1",
  lifecycle: "registered",
  presence: "unseen",
  deployment_status: "idle",
  desired_configuration_uuid: null,
  applied_configuration_uuid: null,
  last_applied_configuration_uuid: null,
  last_seen_at: null,
  candidate: null,
  profile: null,
}
const retired = {
  ...meter,
  uuid: "33333333-3333-4333-8333-333333333333",
  code: "old-meter",
  name: "Retired meter",
  lifecycle: "archived",
  presence: "offline",
  deployment_status: "inactive",
  candidate: null,
}
/** The list status the API filters on, with the portal's precedence. */
const listStatus = (d: Record<string, any>) =>
  d.lifecycle === "archived"
    ? "archived"
    : d.deployment_status === "failed"
      ? "failed"
      : d.deployment_status === "pending"
        ? "updating"
        : d.lifecycle === "deactivated"
          ? "deactivated"
          : d.lifecycle === "registered"
            ? "unconfigured"
            : d.presence
const detail = {
  ...meter,
  retention: { days: 90, source: "platform" },
  draft: null,
  draft_artifact: null,
  configurations: [
    {
      uuid: configuration,
      revision: 1,
      definition_hash: "hash",
      profile_artifact_uuid: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
      profile_uuid: profileId,
      profile_name: "Three-phase Energy Meter",
      profile_revision: 1,
      created_at: ago(86400),
      definition: {
        profile_canonical_json: JSON.stringify(profile),
        mappings: [],
      },
    },
  ],
}
const dashboard = {
  uuid: dashboardId,
  name: "Energy overview",
  revision: 4,
  widgets: [
    {
      id: "voltage",
      schema_version: 2,
      type: "timeseries",
      title: "Voltage",
      description: "",
      config: {
        sources: [
          {
            device_uuid: meterId,
            parameter_uuid: profile.parameters[0].uuid,
            label: "Voltage L1",
            unit: "V",
            data_type: "number",
            precision: null,
            color: "#2563eb",
            base: { label: "Current", color: "#64748b" },
            thresholds: [],
          },
        ],
      },
    },
  ],
  layouts: { lg: [{ i: "voltage", x: 0, y: 0, w: 6, h: 12 }] },
  defaults: { range: { mode: "relative", preset: "6h" }, timezone: "browser", refresh: 5 },
  tags: [],
  folder: null,
  starred: false,
  last_viewed_at: null,
  created_by_name: null,
  updated_by_name: null,
  created_at: ago(86400),
  updated_at: ago(86400),
}

type Options = {
  devices?: Record<string, any>[]
  /** The devices API sorts and echoes meta.sort, as servers with list sorting do. */
  serverSort?: boolean
  details?: Record<string, Record<string, any>>
  /** Pending discovery sources no device has reserved. */
  pending?: number
  latest?: "unavailable" | ((device: string) => Record<string, any>[])
  history?: "unavailable" | "empty"
  alerts?: Record<string, any>[]
  bindings?: Record<string, any>[]
  /** GET devices/{device}/connectivity (spec 018); a monitored device by default. */
  connectivity?: Record<string, any>
  gateways?: Record<string, any>[]
}

/** A device page panel by its heading. */
const panel = (within: Locator, title: string) =>
  within.locator("section").filter({ has: within.page().getByRole("heading", { name: title, exact: true }) })

/** What the runtime reports for a device reporting every minute (spec 018). */
const monitored = {
  revision: 0,
  overrides: { enabled: null, style: null, offline_after_seconds: null, grace_seconds: null, severity: null },
  warning: null,
  mute: null,
  effective: { enabled: true, style: "stays_connected", offline_after_seconds: null, grace_seconds: 120, severity: "warning", poll_interval_seconds: null },
  inherited_from: { enabled: "default", style: "default", offline_after_seconds: "automatic", grace_seconds: "default", severity: "default" },
  style_locked: null,
  state: {
    state: "monitored",
    monitoring_since: ago(86400),
    last_heard_at: ago(3),
    last_observed_at: ago(4),
    anchor_at: ago(3),
    reporting_interval_seconds: 60,
    readings_counted: 64,
    poll_interval_seconds: null,
    offline_after_seconds: 900,
    offline_after_automatic: true,
    suppressed_by_gateway: false,
    interruption: null,
    before_monitoring: false,
  },
  alert: null,
}

async function setup(page: Page, options: Options = {}) {
  const state = {
    errors: [] as string[],
    saved: null as null | Record<string, any>,
    history: [] as URLSearchParams[],
    sorts: [] as string[],
    bindings: [...(options.bindings ?? [])],
    savedBindings: [] as Record<string, any>[],
    dashboards: [structuredClone(dashboard), { ...structuredClone(dashboard), uuid: "other", name: "Other", widgets: [] }] as Record<string, any>[],
    created: null as null | Record<string, any>,
  }
  page.on("pageerror", (error) => state.errors.push(error.message))
  page.on("console", (message) => {
    if (message.type() === "error" && !message.text().includes("Failed to load resource"))
      state.errors.push(message.text())
  })
  const context = {
    uuid: org,
    name: "Acme",
    slug: "acme",
    capabilities: {
      devices: { view: true, manage: true, connections: true, activate: true, command: true },
    },
  }
  await mockMapTiles(page)
  await page.route("**/api/**", async (route) => {
    const request = route.request(),
      url = new URL(request.url()),
      path = url.pathname
    const json = (data: unknown, status = 200) =>
      route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) })
    if (path === "/api/v1/me")
      return json({
        data: {
          id: 1,
          name: "Operator",
          email: "operator@example.test",
          email_verified_at: "2026-01-01",
          capabilities: { platform_administration: false },
          organizations: [context],
        },
      })
    if (path.endsWith("/context")) return json({ data: context })
    if (path.endsWith("/device-profiles"))
      return json({
        data: [{ uuid: profileId, code: "three-phase-energy-meter", name: "Three-phase Energy Meter" }],
        meta: { current_page: 1, last_page: 1, total: 1 },
      })
    if (path.endsWith("/devices")) {
      const lifecycle = url.searchParams.get("lifecycle")
      const statuses = url.searchParams.getAll("status[]")
      const profileUuid = url.searchParams.get("profile_uuid")
      const gatewayUuid = url.searchParams.get("gateway_uuid")
      const rows = (options.devices ?? [meter, idle]).filter(
        (d) =>
          (!lifecycle || (lifecycle === "current" ? d.lifecycle !== "archived" : d.lifecycle === lifecycle)) &&
          (!statuses.length || statuses.includes(listStatus(d)) || (statuses.includes("offline_alert") && Boolean(d.offline_alert))) &&
          (!profileUuid || d.profile?.uuid === profileUuid) &&
          (!gatewayUuid || d.candidate?.gateway.uuid === gatewayUuid),
      )
      const perPage = Number(url.searchParams.get("per_page") ?? 25)
      if (!options.serverSort)
        return json({
          data: rows.slice(0, perPage),
          meta: { current_page: 1, last_page: 1, total: rows.length },
        })
      const sort = url.searchParams.get("sort") ?? "name"
      if (url.searchParams.get("per_page") !== "1") state.sorts.push(sort)
      const key = sort.replace(/^-/, "") === "last_seen" ? "last_seen_at" : "name"
      const sign = sort.startsWith("-") ? -1 : 1
      // Never-seen devices sort last either way, as the API does.
      const sorted = [...rows].sort((a, b) =>
        a[key] === null ? 1 : b[key] === null ? -1 : sign * String(a[key]).localeCompare(String(b[key])),
      )
      return json({
        data: sorted.slice(0, perPage),
        meta: { current_page: 1, last_page: 1, total: rows.length, sort },
      })
    }
    const one = /\/devices\/([^/]+)$/.exec(path)?.[1]
    if (one && request.method() === "PATCH") {
      state.saved = request.postDataJSON()
      const row = (options.devices ?? [meter, idle]).find((d) => d.uuid === one)!
      Object.assign(row, state.saved, { draft_revision: row.draft_revision + 1 })
      return json({ data: { ...detail, ...row } })
    }
    if (one && (options.details?.[one] || one === meterId))
      return json({ data: options.details?.[one] ?? detail })
    // A device configured through Discovery has no guided setup.
    if (/\/devices\/[^/]+\/onboarding$/.test(path)) return json({ data: null })
    if (/\/devices\/[^/]+\/connectivity$/.test(path)) return json({ data: options.connectivity ?? monitored })
    if (path.endsWith("/measurements/latest") && options.latest === "unavailable")
      return json({ message: "The device runtime is unavailable." }, 503)
    if (path.endsWith("/measurements/latest") && options.latest)
      return json({ presence: "online", data: options.latest(path.split("/").at(-3)!) })
    if (path.endsWith("/measurements/history") && options.history) {
      state.history.push(url.searchParams)
      return options.history === "unavailable"
        ? json({ message: "The device runtime is unavailable." }, 503)
        : json({ data: [] })
    }
    if (path.endsWith("/measurements/records"))
      return json({
        data: [],
        meta: {
          from: url.searchParams.get("from"),
          to: url.searchParams.get("to"),
          limit: Number(url.searchParams.get("limit")),
          page_size: Number(url.searchParams.get("page_size")),
          returned: 0,
          consumed: 0,
          next_cursor: null,
          has_more: false,
          limit_reached: false,
        },
      })
    if (path.endsWith("/location-bindings")) return json({ data: state.bindings })
    const bound = /\/location-bindings\/([^/]+)$/.exec(path)?.[1]
    if (bound && request.method() === "PUT") {
      const input = request.postDataJSON()
      state.savedBindings.push(input)
      const saved = {
        ...input,
        schema_version: "location-binding.v1",
        uuid: "abababab-abab-4bab-8bab-abababababab",
        revision: input.revision + 1,
        organization_uuid: org,
        device_uuid: bound,
        device_name: "GPS Demo Tracker",
        generation: 1,
        pairing: "same_event",
      }
      state.bindings = [...state.bindings.filter((b) => b.device_uuid !== bound), saved]
      return json({ data: saved })
    }
    if (path.endsWith("/measurements/latest"))
      return json({
        presence: "online",
        configuration_uuid: configuration,
        data: profile.parameters.map((p) => ({
          parameter_uuid: p.uuid,
          key: p.key,
          label: p.label,
          data_type: p.data_type,
          unit: p.unit,
          value: values[p.key],
          quality: "good",
          observed_at: ago(3),
          received_at: ago(3),
          historical: false,
        })),
      })
    if (path.endsWith("/measurements/history")) {
      const parameter = profile.parameters.find(
        (p) => p.uuid === url.searchParams.get("parameter_uuid"),
      )!
      return json({
        data: [
          {
            configuration_uuid: configuration,
            unit: parameter.unit,
            data_type: parameter.data_type,
            points: Array.from({ length: 30 }, (_, i) => ({
              at: ago((30 - i) * 120),
              value: values[parameter.key] + Math.sin(i / 3),
              count: 1,
            })),
          },
        ],
      })
    }
    if (path.endsWith("/commands"))
      return json({
        data: [
          {
            uuid: "cmd-1",
            actor_name: "Operator",
            configuration_uuid: configuration,
            parameter_uuid: profile.parameters[0].uuid,
            value: 230,
            status: "observed",
            confirmed_at: ago(600),
            expires_at: ago(570),
            sent_at: ago(600),
            completed_at: ago(598),
            diagnostic: null,
            created_at: ago(610),
          },
        ],
      })
    if (path.endsWith("/alerts") && options.alerts) {
      const workflow = url.searchParams.get("workflow")
      const rows = options.alerts.filter((a) => !workflow || a.workflow_uuid === workflow)
      return json({ data: rows, meta: { current_page: 1, last_page: 1, total: rows.length } })
    }
    if (path.endsWith("/alerts"))
      return json({
        data:
          url.searchParams.get("device") === meterId
            ? [
                {
                  uuid: "alert-1",
                  workflow_uuid: "wf-1",
                  workflow_name: "Phase voltage band",
                  operation_uuid: "op-1",
                  device_uuid: meterId,
                  episode: 1,
                  condition: "active",
                  activated_at: ago(300),
                  cleared_at: null,
                  acknowledged_at: null,
                  may_acknowledge: true,
                  acknowledged_by: null,
                  execution_stopped_reason: null,
                },
              ]
            : [],
        meta: { current_page: 1, last_page: 1, total: 1 },
      })
    const saving = state.dashboards.find((d) => path.endsWith(`/dashboards/${d.uuid}`))
    if (saving && request.method() === "PUT") {
      state.saved = request.postDataJSON()
      Object.assign(saving, state.saved, { revision: saving.revision + 1 })
      return json({ data: saving })
    }
    if (path.endsWith("/dashboards") && request.method() === "POST") {
      state.created = request.postDataJSON()
      const created = { ...dashboard, ...state.created, uuid: "new-dashboard", revision: 1 }
      state.dashboards.push(created)
      return json({ data: created }, 201)
    }
    if (path.endsWith("/dashboards")) return json({ data: state.dashboards })
    if (path.endsWith("/gateways"))
      return json({ data: options.gateways ?? [{ ...gateway, devices_count: 1 }], meta: { current_page: 1, last_page: 1, total: 1 } })
    if (path.endsWith("/sparkplug-connections"))
      return json({
        data: [
          { uuid: gateway.connection_uuid, name: "Local simulator", group_id: "simulator-group", host_id: "h", status: "ready", diagnostic: null },
          { uuid: "c2", name: "Warehouse sensors", group_id: "warehouse", host_id: "h2", status: "provisioning", diagnostic: null },
        ],
        meta: { current_page: 1, last_page: 1, total: 2 },
      })
    if (path.endsWith("/discovery-candidates") && url.searchParams.get("available") === "1")
      return json({
        data: [],
        meta: { current_page: 1, last_page: 1, total: options.pending ?? 0 },
      })
    if (path.endsWith("/discovery-candidates"))
      return json({ data: [candidate], meta: { current_page: 1, last_page: 1, total: 1 } })
    return json({ data: [] })
  })
  return state
}

async function axe(page: Page) {
  // Toggles and tabs fade their colours; scan once no transition is running.
  await page.waitForFunction(() => document.getAnimations().length === 0)
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])
}

async function fitsPhone(page: Page) {
  await page.setViewportSize({ width: 390, height: 844 })
  // Charts resize on the next ResizeObserver callback, so let the layout settle.
  await expect
    .poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    .toBe(true)
}

test("resuming a device at the billing account's limit says why once", async ({ page }) => {
  const refusal = "Your billing account's device limit (3) is reached. Deactivate a device or contact the platform operator."
  await setup(page, { details: { [meterId]: { ...detail, lifecycle: "deactivated", presence: "offline", operation: null } } })
  await page.route(`**/api/v1/organizations/${org}/devices/${meterId}/lifecycle`, (route) =>
    route.fulfill({ status: 422, json: { message: refusal, errors: { device: [refusal] } } }),
  )
  // On a slow machine the page asks about the operation before the refusal arrives.
  await page.route(`**/api/v1/organizations/${org}/devices/${meterId}/operations/*`, (route) =>
    route.fulfill({ status: 404, json: { message: "Not Found" } }),
  )
  await page.goto(`${base}/devices/${meterId}`)

  await page.getByRole("button", { name: "Device actions" }).click()
  await page.getByRole("menuitem", { name: "Resume device" }).click()
  await page.getByRole("alertdialog").getByRole("button", { name: "Resume device" }).click()
  await expect(page.getByText(refusal)).toHaveCount(1)
  await expect(page.getByText(`${refusal} ${refusal}`)).toHaveCount(0)
})

test("device directory links profiles and gateways, hides archived devices and filters by lifecycle", async ({ page }) => {
  const state = await setup(page, { devices: [meter, idle, retired] })
  await page.goto(`${base}/devices`)
  await expect(page).toHaveTitle("Devices · IoT OS")
  await expect(page.getByRole("heading", { name: "Devices", level: 1 })).toBeVisible()
  // Archived devices stay out of the default list, and the footer says so.
  await expect(page.getByRole("status").filter({ hasText: "2 devices" })).toBeVisible()
  await expect(page.getByText("1 archived device hidden")).toBeVisible()
  await expect(page.getByRole("link", { name: "Retired meter" })).toHaveCount(0)
  await expect(page.getByRole("radiogroup", { name: "Lifecycle" })).toHaveCount(0)
  // Status tabs count the rows they open, asked of the list itself.
  const tabs = page.getByRole("radiogroup", { name: "Status" })
  await expect(tabs.getByRole("radio", { name: "All 2" })).toBeChecked()
  await tabs.getByRole("radio", { name: /^Needs setup/ }).click()
  await expect(page).toHaveURL(/status=unconfigured/)
  await expect(page.getByRole("link", { name: "Energy Meter Simulator" })).toHaveCount(0)
  // The open tab says which status it is, so it is not repeated as a filter.
  await expect(page.getByRole("group", { name: "Active filters" })).toHaveCount(0)
  await tabs.getByRole("radio", { name: /^All/ }).click()
  await expect(page).not.toHaveURL(/status=/)
  const row = page.getByRole("row", { name: /Energy Meter Simulator/ })
  await expect(row.getByRole("link", { name: "Three-phase Energy Meter" })).toHaveAttribute(
    "href",
    `${base}/device-profiles/${profileId}`,
  )
  await expect(row.getByRole("link", { name: "Simulator gateway" })).toHaveAttribute(
    "href",
    `${base}/gateways/${gatewayId}`,
  )
  await expect(row.getByText("Online", { exact: true })).toBeVisible()

  // Lifecycle sits in Filters: the default first, then each lifecycle, then All.
  await page.getByRole("button", { name: "Filters" }).click()
  const lifecycle = page.getByRole("combobox", { name: "Lifecycle", exact: true })
  await expect(lifecycle).toHaveText("Not archived")
  await lifecycle.click()
  await expect(page.getByRole("option")).toHaveText(["Not archived", "Registered", "Active", "Deactivated", "Archived", "All"])
  await page.getByRole("option", { name: "Registered" }).click()
  await expect(page).toHaveURL(/lifecycle=registered/)
  await expect(lifecycle).toBeFocused()
  await page.keyboard.press("Escape")
  await expect(page.getByRole("button", { name: "Filters, 1 active" })).toHaveAttribute("aria-expanded", "false")
  await expect(page.getByRole("status").filter({ hasText: "1 device match" })).toBeVisible()
  await expect(page.getByRole("link", { name: "Energy Meter Simulator" })).toHaveCount(0)
  await expect(page.getByRole("group", { name: "Active filters" })).toContainText("Lifecycle: Registered")
  await expect(page.getByText("archived device hidden")).toHaveCount(0)

  // Removing the chip returns to the default; the footer's Show includes archived devices.
  await page.getByRole("button", { name: "Remove Lifecycle filter" }).click()
  await expect(page).not.toHaveURL(/lifecycle=/)
  await page.getByRole("button", { name: "Show archived devices" }).click()
  await expect(page).toHaveURL(/lifecycle=all/)
  await expect(page.getByRole("status").filter({ hasText: "3 devices" })).toBeVisible()
  await expect(page.getByRole("row", { name: /Retired meter/ }).getByText("Archived")).toBeVisible()
  await expect(page.getByRole("group", { name: "Active filters" })).toContainText("Lifecycle: All")
  await axe(page)
  await fitsPhone(page)
  expect(state.errors).toEqual([])
})

test("device toolbar keeps search beside icon buttons and filters by status on the server", async ({ page }) => {
  const state = await setup(page, { devices: [meter, { ...idle, deployment_status: "pending" }, generated], pending: 2 })
  await page.setViewportSize({ width: 1280, height: 800 })
  await page.goto(`${base}/devices`)
  const toolbar = page.locator('[data-slot="data-table-toolbar"]')
  await expect(toolbar.getByRole("searchbox", { name: "Search devices" })).toBeVisible()
  // Each button shows only its icon; a tooltip and the accessible name say what it does.
  for (const name of ["Filters", "Columns"]) {
    const button = toolbar.getByRole("button", { name })
    await expect(button).toHaveText("")
    await button.hover()
    await expect(page.getByRole("tooltip")).toHaveText(name)
    // Leave first: a pointer that jumps between buttons reads as heading for the open tooltip.
    await page.mouse.move(0, 0, { steps: 4 })
    await expect(page.getByRole("tooltip")).toHaveCount(0)
  }
  const discovery = toolbar.getByRole("link", { name: "2 sources waiting in Discovery" })
  await expect(discovery).toHaveText("2")
  await discovery.hover()
  await expect(page.getByRole("tooltip")).toHaveText("2 sources waiting in Discovery")
  await page.mouse.move(0, 0, { steps: 4 })
  await expect(page.getByRole("tooltip")).toHaveCount(0)

  // Statuses without a tab are under Filters; picking two asks the server for both.
  await toolbar.getByRole("button", { name: "Filters" }).click()
  await page.getByRole("combobox", { name: "Other statuses", exact: true }).click()
  await expect(page.getByRole("option")).toHaveText([
    "Offline alert",
    "Not seen yet",
    "Connection unknown",
    "Updating",
    "Configuration failed",
    "Deactivated",
  ])
  await page.getByRole("option", { name: "Not seen yet" }).click()
  await page.getByRole("option", { name: "Updating" }).click()
  await expect(page).toHaveURL(/status=unseen&status=updating/)
  // The list closes first and hands focus back; the next Escape closes Filters.
  await page.keyboard.press("Escape")
  await expect(page.getByRole("combobox", { name: "Other statuses", exact: true })).toBeFocused()
  await page.keyboard.press("Escape")
  await expect(toolbar.getByRole("button", { name: "Filters, 1 active" })).toHaveAttribute("aria-expanded", "false")
  const table = page.getByRole("table")
  await expect(table.getByRole("row", { name: /D1/ })).toBeVisible()
  await expect(table.getByRole("row", { name: /Energy Meter Simulator/ })).toHaveCount(0)
  await expect(page.getByRole("group", { name: "Active filters" })).toContainText("Status: Not seen yet, Updating")
  await expect(toolbar.getByRole("button", { name: "Filters, 1 active" })).toHaveText("1")
  await expect(page.getByRole("status").filter({ hasText: "1 device match" })).toBeVisible()
  // Focus is back on Filters, which names itself in a tooltip until Escape.
  await expect(page.getByRole("tooltip")).toHaveText("Filters, 1 active")
  await page.keyboard.press("Escape")
  await expect(page.getByRole("tooltip")).toHaveCount(0)
  await axe(page)

  // Phones (spec 033): 36 px buttons with 44 px targets and the Filters sheet wrap under the search, all on screen.
  await page.setViewportSize({ width: 375, height: 812 })
  await expect(toolbar.getByRole("button", { name: "Filters, 1 active" })).toHaveText("Filters1")
  const columns = (await toolbar.getByRole("button", { name: "Columns" }).boundingBox())!
  expect(columns.x + columns.width).toBeLessThanOrEqual(375)
  expect([columns.width, columns.height]).toEqual([36, 36])
  // Just outside the drawn button is still the button.
  const below = { x: columns.x + 18, y: columns.y + 39 }
  expect(await page.evaluate(({ x, y }) => document.elementFromPoint(x, y)?.closest("button")?.getAttribute("aria-label"), below)).toBe("Columns")
  await expect
    .poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    .toBe(true)
  expect(state.errors).toEqual([])
})

test("the overview's chart shows any reading, each unit on its own plot", async ({ page }) => {
  const state = await setup(page)
  await page.goto(`${base}/devices/${meterId}`)
  const legend = page.getByRole("table", { name: "Chart legend" })
  const picker = page.getByRole("combobox", { name: "Charted readings", exact: true })
  // It starts with the readings that compare best, and says which.
  await expect(picker).toHaveText("Voltage L1, Voltage L2, Voltage L3, Average voltage")
  await expect(page.getByRole("img", { name: / over time$/ })).toHaveCount(1)

  // Any other numeric reading can join; it has another unit, so another plot.
  await picker.click()
  await page.getByRole("combobox", { name: "Search charted readings" }).fill("imported")
  await page.getByRole("option", { name: /Imported energy/ }).click()
  await page.keyboard.press("Escape")
  await expect(legend.getByRole("row", { name: /Imported energy/ })).toBeVisible()
  await expect(page.getByRole("img", { name: "Readings in V over time" })).toBeVisible()
  await expect(page.getByRole("img", { name: "Readings in kWh over time" })).toBeVisible()
  await axe(page)
  await page.screenshot({ path: test.info().outputPath("overview-chart.png"), fullPage: true })

  // Nothing chosen says what to do, and the picker stays.
  await picker.click()
  for (const name of [/Voltage L1/, /Voltage L2/, /Voltage L3/, /Average voltage/, /Imported energy/])
    await page.getByRole("option", { name }).click()
  await page.keyboard.press("Escape")
  await expect(page.getByText("Choose up to 6 readings to chart.")).toBeVisible()
  await expect(picker).toHaveText("Choose readings")

  // A phone keeps the picker on screen.
  await page.setViewportSize({ width: 320, height: 700 })
  await expect(picker).toBeVisible()
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await picker.click()
  await page.getByRole("option", { name: /Imported energy/ }).click()
  await page.getByRole("option", { name: /Voltage L1/ }).click()
  await page.keyboard.press("Escape")
  await expect(legend.getByRole("row")).toHaveCount(3)
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  // The page never scrolls sideways, so the legend itself must fit: its last figure is on screen.
  const last = (await legend.getByRole("columnheader", { name: "Last" }).boundingBox())!
  expect(last.x + last.width).toBeLessThanOrEqual(320)
  await expect(page.getByRole("dialog", { name: "Charted readings" })).toHaveCount(0)
  await legend.scrollIntoViewIfNeeded()
  await page.screenshot({ path: test.info().outputPath("overview-chart-phone.png") })
  expect(state.errors).toEqual([])
})

for (const [history, text] of [
  ["empty", "No readings in the last 1 h. A longer range may have some."],
  ["unavailable", "The chart is unavailable right now."],
] as const)
  test(`the overview's chart stays and says so when its history is ${history}`, async ({ page }) => {
    await setup(page, { history })
    await page.goto(`${base}/devices/${meterId}`)
    await expect(page.getByText(text)).toBeVisible({ timeout: 20_000 })
    await expect(page.getByRole("combobox", { name: "Charted readings" })).toBeVisible()
  })

test("device overview leads with readings and links profile, gateway, dashboards and alerts", async ({ page }) => {
  const state = await setup(page)
  await page.goto(`${base}/devices/${meterId}`)
  await expect(page.getByRole("heading", { name: "Energy Meter Simulator", level: 1 })).toBeVisible()
  await expect(page.getByRole("link", { name: "Back to Devices" })).toHaveAttribute("href", `${base}/devices`)
  await expect(page.getByText("Configuration applied rev 1")).toBeVisible()
  await expect(page.getByRole("tab", { name: "Control" })).toBeVisible()
  const readings = page.getByRole("table").first()
  await expect(readings.getByRole("row", { name: /Voltage L1/ })).toContainText("230.0")
  await expect(readings.getByRole("row", { name: /Imported energy/ })).toContainText("100.263")
  await expect(page.getByRole("table", { name: "Chart legend" })).toContainText("Voltage L3")
  const facts = page.getByRole("region", { name: "Device facts" })
  const activity = panel(page.locator("main"), "Activity")
  await expect(facts.getByRole("link", { name: "Three-phase Energy Meter" })).toHaveAttribute(
    "href",
    `${base}/device-profiles/${profileId}`,
  )
  await expect(facts.getByRole("link", { name: "Simulator gateway" })).toBeVisible()
  await expect(facts.getByRole("link", { name: "Energy overview" })).toHaveAttribute(
    "href",
    `${base}/dashboards/${dashboardId}`,
  )
  await expect(facts.getByRole("link", { name: "Other" })).toHaveCount(0)
  await expect(activity.getByRole("link", { name: "Phase voltage band" })).toBeVisible()
  await expect(activity.getByText("1 active")).toBeVisible()
  await expect(activity.getByText("Confirmed")).toBeVisible()
  // Nothing stands beside the readings, and a good value says nothing about its quality.
  await expect(page.getByRole("complementary", { name: "Device summary" })).toHaveCount(0)
  await expect(page.getByRole("columnheader", { name: "Quality" })).toHaveCount(0)
  await facts.getByRole("button", { name: "All details" }).click()
  const details = page.getByRole("dialog", { name: "Energy Meter Simulator" })
  await expect(details.getByText(meterId)).toBeVisible()
  await expect(details.getByText("1 panel")).toBeVisible()
  await axe(page)
  await page.keyboard.press("Escape")
  await expect(details).toHaveCount(0)
  await axe(page)

  await page.getByRole("button", { name: "Device actions" }).click()
  await expect(page.getByRole("menuitem", { name: /Archive device/ })).toBeDisabled()
  await expect(page.getByRole("menuitem", { name: /Archive device/ })).toContainText(
    "Deactivate the device",
  )
  await page.getByRole("menuitem", { name: "Edit details" }).click()
  await expect(page.getByRole("dialog", { name: "Edit details" })).toBeVisible()
  await expect(page.getByLabel("Device name")).toHaveValue("Energy Meter Simulator")
  await page.keyboard.press("Escape")
  await expect(page.getByRole("dialog", { name: "Edit details" })).toHaveCount(0)

  await readings.getByRole("button", { name: "Add Voltage L1 to a dashboard" }).click()
  const add = page.getByRole("dialog", { name: "Add to dashboard" })
  await expect(add.getByRole("checkbox", { name: /^Voltage L1/ })).toBeChecked()
  await expect(add.getByRole("radio", { name: /^Status/ })).toBeChecked()
  await add.getByRole("checkbox", { name: /^Voltage L2/ }).click()
  await expect(add.getByRole("radio", { name: /^Time series/ })).toBeChecked()
  await expect(add.getByRole("radio", { name: /^Time series/ })).toHaveAccessibleName(/One unit/)
  await add.getByRole("combobox", { name: "Dashboard" }).click()
  await page.getByRole("option", { name: "Energy overview" }).click()
  await add.getByRole("button", { name: "Add panel" }).click()
  await expect.poll(() => state.saved?.revision).toBe(4)
  const widget = state.saved!.widgets.at(-1)
  expect(widget.type).toBe("timeseries")
  expect(widget.title).toBe("Energy Meter Simulator · Time series")
  expect(widget.config.sources.map((s: { label: string }) => s.label)).toEqual(["Voltage L1", "Voltage L2"])
  expect(widget.config.sources[0].device_uuid).toBe(meterId)
  expect(state.saved!.layouts.lg.map((item: { i: string }) => item.i)).toContain(widget.id)
  await expect(page.getByText("Added to Energy overview")).toBeVisible()
  // The dialog stays open to add more panels to the same dashboard.
  await expect(add.getByRole("status")).toHaveText(
    "Added Energy Meter Simulator · Time series to Energy overview. Choose more parameters to add another panel.",
  )
  await expect(add.getByRole("checkbox", { name: /^Voltage L2/ })).not.toBeChecked()
  await expect(add.getByText("Voltage L2").locator("..")).toContainText("On dashboard")
  await add.getByRole("button", { name: "Done" }).click()
  await expect(page.getByRole("dialog", { name: "Add to dashboard" })).toHaveCount(0)
  await fitsPhone(page)
  expect(state.errors).toEqual([])
})

test("add to dashboard creates a dashboard with the first panel and keeps adding to it", async ({ page }) => {
  const state = await setup(page)
  await page.goto(`${base}/devices/${meterId}`)
  await page.getByRole("button", { name: "Add to dashboard", exact: true }).click()
  const add = page.getByRole("dialog", { name: "Add to dashboard" })
  await add.getByRole("combobox", { name: "Dashboard" }).click()
  await page.getByRole("combobox", { name: "Search dashboard" }).fill("energy overview")
  // An existing name, in any case, offers no create item.
  await expect(page.getByRole("option", { name: "Energy overview" })).toBeVisible()
  await expect(page.getByRole("option", { name: /New dashboard/ })).toHaveCount(0)
  await page.getByRole("combobox", { name: "Search dashboard" }).fill("Meter A")
  await page.getByRole("option", { name: "New dashboard “Meter A”" }).click()
  await expect(add.getByRole("combobox", { name: "Dashboard" })).toHaveText("Meter A (new)")
  await add.getByRole("checkbox", { name: /^Voltage L1/ }).click()
  await add.getByRole("button", { name: "Create and add panel" }).click()
  await expect.poll(() => state.created?.name).toBe("Meter A")
  expect(state.created!.widgets).toHaveLength(1)
  expect(state.created!.widgets[0].config.sources[0].device_uuid).toBe(meterId)
  expect(state.created!.layouts.lg.map((item: { i: string }) => item.i)).toEqual([state.created!.widgets[0].id])
  await expect(page.getByText("Created Meter A")).toBeVisible()
  await expect(add.getByRole("combobox", { name: "Dashboard" })).toHaveText("Meter A")
  await expect(add.getByRole("status")).toContainText("to Meter A")

  await add.getByRole("checkbox", { name: /^Imported energy/ }).click()
  await add.getByRole("button", { name: "Add panel" }).click()
  await expect.poll(() => state.saved?.widgets.length).toBe(2)
  expect(state.saved!.revision).toBe(1)
  expect(state.saved!.name).toBe("Meter A")
  await expect(add.getByRole("status")).toContainText("Added 2 panels to Meter A")
  await add.getByRole("button", { name: "Done" }).click()
  await expect(add).toHaveCount(0)
  expect(state.errors).toEqual([])
})

test("an adapter-fed device names its adapter, never the adapter's publisher gateway", async ({ page }) => {
  const adapterId = "abababab-abab-4bab-8bab-abababababab"
  const publisher = {
    ...gateway,
    uuid: "cdcdcdcd-cdcd-4dcd-8dcd-cdcdcdcdcdcd",
    name: "Manufacturer water meter",
    edge_node_id: `adapter-${adapterId}`,
    group_id: `adapters-${org}`,
    adapter: { uuid: adapterId, name: "Manufacturer water meter" },
  }
  const fed = {
    ...candidate,
    source_device_id: "src-4f2a9c",
    gateway: publisher,
    adapter: { uuid: adapterId, name: "Manufacturer water meter", candidate_uuid: null, serial: "WM-1042" },
  }
  const state = await setup(page, {
    devices: [{ ...meter, candidate: fed }, { ...meter, uuid: "efefefef-efef-4fef-8fef-efefefefefef", code: "line-meter", name: "Line meter" }],
    details: { [meterId]: { ...detail, candidate: fed } },
  })
  await page.goto(`${base}/devices`)
  const row = page.getByRole("row", { name: /Energy Meter Simulator/ })
  await expect(row.getByRole("link", { name: "Adapter: Manufacturer water meter" })).toHaveAttribute(
    "href",
    `${base}/device-adapters/${adapterId}`,
  )
  await expect(page.locator(`a[href$="/gateways/${publisher.uuid}"]`)).toHaveCount(0)
  // A device behind a gateway people run still links that gateway.
  await expect(page.getByRole("row", { name: /Line meter/ }).getByRole("link", { name: "Simulator gateway" })).toHaveAttribute(
    "href",
    `${base}/gateways/${gatewayId}`,
  )
  await axe(page)

  await page.goto(`${base}/devices/${meterId}`)
  const facts = page.getByRole("region", { name: "Device facts" })
  await expect(facts.getByText("Adapter", { exact: true })).toBeVisible()
  await expect(facts.getByRole("link", { name: "Manufacturer water meter" })).toHaveAttribute(
    "href",
    `${base}/device-adapters/${adapterId}`,
  )
  await facts.getByRole("button", { name: "All details" }).click()
  await expect(page.getByRole("dialog").getByText("WM-1042")).toBeVisible()
  await expect(page.locator(`a[href$="/gateways/${publisher.uuid}"]`)).toHaveCount(0)
  await axe(page)
  expect(state.errors).toEqual([])
})

test("gateways list their devices and discovery shows a clearable gateway filter", async ({ page }) => {
  const state = await setup(page)
  // Broker connections have their own page under Connect.
  await page.goto(`${base}/connections`)
  await expect(page.getByRole("button", { name: "Provision", exact: true })).toBeVisible()
  // Links from before the gateway page still open it, and it asks only for its own devices.
  const gatewayDevices = page.waitForRequest((r) => {
    const url = new URL(r.url())
    return url.pathname.endsWith("/devices") && url.searchParams.get("gateway_uuid") === gatewayId
  })
  await page.goto(`${base}/gateways?gateway=${gatewayId}`)
  await gatewayDevices
  await expect(page).toHaveURL(`${base}/gateways/${gatewayId}`)
  await expect(page.getByRole("heading", { name: "Simulator gateway", level: 1 })).toBeVisible()
  await expect(page.getByRole("link", { name: "Energy Meter Simulator" })).toBeVisible()
  // One table per tab, and the address keeps the tab through a reload.
  const sections = page.getByRole("tablist", { name: "Gateway sections" })
  await expect(sections.getByRole("tab", { name: "Devices" })).toHaveAttribute("aria-selected", "true")
  await expect(page.getByRole("table", { name: "Sources from this gateway" })).toHaveCount(0)
  await sections.getByRole("tab", { name: "Sources" }).click()
  await expect(page).toHaveURL(`${base}/gateways/${gatewayId}?tab=sources`)
  await page.reload()
  await expect(sections.getByRole("tab", { name: "Sources" })).toHaveAttribute("aria-selected", "true")
  const sources = page.getByRole("tabpanel", { name: "Sources" })
  await expect(sources.getByRole("table", { name: "Sources from this gateway" })).toContainText("meter")
  await expect(page.getByRole("table", { name: "Devices on this gateway" })).toHaveCount(0)
  await expect(sources.getByRole("link", { name: "Open in discovery" })).toHaveAttribute("href", `${base}/discovery?gateway=${gatewayId}`)
  await axe(page)
  await sections.getByRole("tab", { name: "Devices" }).click()
  await expect(page).toHaveURL(`${base}/gateways/${gatewayId}`)
  await expect(page.getByRole("link", { name: "Energy Meter Simulator" })).toBeVisible()
  // Firmware replaced Get credentials, and server commands are not shown in the portal.
  await expect(page.getByRole("button", { name: "Get credentials" })).toHaveCount(0)
  await page.getByRole("button", { name: "Firmware", exact: true }).click()
  const firmware = page.getByRole("dialog", { name: "Gateway firmware" })
  await expect(firmware.getByRole("combobox", { name: "Gateway health" })).toBeVisible()
  await expect(firmware).not.toContainText("artisan")
  await page.keyboard.press("Escape")
  await axe(page)
  // The list takes each gateway's device count from the gateways index, not from every device.
  const everyDevice: string[] = []
  page.on("request", (r) => {
    const url = new URL(r.url())
    if (url.pathname.endsWith("/devices") && !url.searchParams.has("gateway_uuid")) everyDevice.push(url.search)
  })
  await page.getByRole("link", { name: "Back to Gateways" }).click()
  const listed = page.getByRole("table", { name: "Gateways" }).getByRole("row", { name: /Simulator gateway/ })
  await expect(listed.getByRole("cell", { name: "1", exact: true })).toBeVisible()
  expect(everyDevice).toEqual([])
  await page.getByRole("link", { name: "1 source" }).click()
  await expect(page).toHaveURL(`${base}/discovery?gateway=${gatewayId}`)
  await expect(page.getByText("Gateway: Simulator gateway")).toBeVisible()
  await page.getByLabel("Search discovered sources").fill("met")
  await expect(page).toHaveURL(/search=met/)
  await page.getByRole("button", { name: "Remove Gateway filter" }).click()
  await expect(page).toHaveURL(`${base}/discovery?search=met`)
  await axe(page)
  await fitsPhone(page)
  expect(state.errors).toEqual([])
})

const generated = {
  ...meter,
  uuid: "33333333-3333-4333-8333-333333333333",
  code: "device-ef7b2376-8fdb-4371-a8fa-f0426d457632",
  name: "Boiler room sensor",
  // A live session that has not sent data for days.
  presence: "online",
  last_seen_at: ago(5 * 86400),
  candidate: null,
}

test("device directory shows one health status, short codes, pending sources and phone cards", async ({ page }, info) => {
  const state = await setup(page, {
    devices: [meter, idle, generated],
    pending: 2,
    details: { [generated.uuid]: { ...detail, ...generated } },
  })
  await page.setViewportSize({ width: 1280, height: 800 })
  await page.goto(`${base}/devices`)
  const table = page.getByRole("table")
  await expect(table.getByRole("columnheader")).toHaveText(["", "Device", "Device code", "Status", "Last seen", "Profile", "Gateway", "Actions"])
  const lastSeen = await table.getByRole("columnheader", { name: "Last seen" }).boundingBox()
  expect(lastSeen!.x + lastSeen!.width).toBeLessThanOrEqual(1280)
  await expect(page.getByRole("link", { name: "Manufacturer MQTT device" })).toHaveCount(0)
  await expect(page.getByRole("link", { name: "Add device" })).toBeVisible()

  const row = table.getByRole("row", { name: /Boiler room sensor/ })
  await expect(row.getByRole("button", { name: `Copy device code ${generated.code}` })).toHaveText("device-ef7b…7632")
  // Presence and freshness are separate: the status says Online, Last seen says the data is late.
  await expect(row.getByText("Online", { exact: true })).toBeVisible()
  await expect(row.getByText("5 d ago")).toBeVisible()
  await expect(row.locator('[data-slot="freshness"]')).toHaveAttribute("data-state", "late")
  await expect(table.getByRole("row", { name: /D1/ }).getByText("Needs configuration")).toBeVisible()
  await expect(table.getByRole("row", { name: /D1/ }).getByText("testing-d1")).toBeVisible()
  await row.getByText("Online", { exact: true }).hover()
  await expect(page.getByRole("tooltip")).toContainText("LifecycleActive")
  await expect(page.getByRole("tooltip")).toContainText("ConnectionOnline, no recent data")
  await expect(page.getByRole("tooltip")).toContainText("Last seen5 d ago")
  await expect(page.getByRole("tooltip")).toContainText("ConfigurationApplied")
  await page.keyboard.press("Escape")
  await expect(page.getByRole("tooltip")).toHaveCount(0)

  // Waiting sources are a quiet toolbar link to Discovery instead of a banner.
  await expect(page.getByRole("link", { name: "2 sources waiting in Discovery" })).toHaveAttribute(
    "href",
    `${base}/discovery`,
  )
  await axe(page)
  await page.screenshot({ path: info.outputPath("devices-desktop.png") })

  await page.setViewportSize({ width: 375, height: 812 })
  await expect(page.getByRole("table")).toBeHidden()
  const cards = page.getByRole("list", { name: "Devices" })
  await expect(cards.getByRole("listitem")).toHaveCount(3)
  const card = cards.getByRole("listitem").filter({ hasText: "Boiler room sensor" })
  await expect(card).toContainText("Online")
  await expect(card).toContainText("Last seen 5 d ago")
  await expect(card).toContainText("Three-phase Energy Meter")
  await expect(page.getByRole("link", { name: "Add device" })).toBeInViewport()
  await expect
    .poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    .toBe(true)
  await page.screenshot({ path: info.outputPath("devices-phone.png") })
  await card.getByRole("link", { name: "Boiler room sensor" }).click()
  await expect(page).toHaveURL(`${base}/devices/${generated.uuid}`)
  // Errors from the device page arrive after the URL changes, so wait for it to render.
  await expect(page.getByRole("heading", { name: "Boiler room sensor", level: 1 })).toBeVisible()
  expect(state.errors).toEqual([])
})

test("device names and codes copy in one click and quick edit renames from the row menu", async ({ page, context }) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"])
  const devices = [{ ...meter }, { ...idle }, { ...generated }]
  const state = await setup(page, { devices })
  await page.setViewportSize({ width: 1280, height: 800 })
  await page.goto(`${base}/devices`)
  const table = page.getByRole("table")
  const row = table.getByRole("row", { name: /Boiler room sensor/ })

  // The code copies in full although it shows shortened, and copying does not open the device.
  await row.getByRole("button", { name: `Copy device code ${generated.code}` }).click()
  await expect(row.getByRole("button", { name: "Copied device code" })).toBeVisible()
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(generated.code)
  await expect(page).toHaveURL(`${base}/devices`)
  // The name is the row's link, so a button beside it copies it.
  await row.hover()
  await row.getByRole("button", { name: "Copy device name" }).click()
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe("Boiler room sensor")
  await expect(page).toHaveURL(`${base}/devices`)

  await row.getByRole("button", { name: "Actions for Boiler room sensor" }).click()
  await page.getByRole("menuitem", { name: "Quick edit" }).click()
  const dialog = page.getByRole("dialog", { name: "Quick edit" })
  await expect(dialog.getByLabel("Device name")).toBeFocused()
  await dialog.getByLabel("Device name").fill("Boiler room east")
  await dialog.getByLabel("Tags").fill("Energy, Line 2")
  await dialog.getByRole("button", { name: "Save" }).click()
  await expect(dialog).toHaveCount(0)
  // Only the quick fields change; the code and revision come from the row.
  expect(state.saved).toEqual({
    name: "Boiler room east",
    code: generated.code,
    description: null,
    tags: ["Energy", "Line 2"],
    draft_revision: generated.draft_revision,
  })
  await expect(table.getByRole("row", { name: /Boiler room east/ })).toBeVisible()
  expect(state.errors).toEqual([])
})

test("quick edit over someone else's change is refused, and saving again keeps what they changed", async ({ page }) => {
  const row = { ...generated, tags: [] as string[] }
  const state = await setup(page, { devices: [meter, row], details: { [row.uuid]: row } })
  const sent: Record<string, any>[] = []
  await page.route(`**/devices/${row.uuid}`, (route) => {
    if (route.request().method() !== "PATCH") return route.fallback()
    const body = route.request().postDataJSON()
    sent.push(body)
    return body.draft_revision === row.draft_revision
      ? route.fallback()
      : route.fulfill({ status: 409, json: { message: "The device changed. Refresh before saving." } })
  })
  await page.setViewportSize({ width: 1280, height: 800 })
  await page.goto(`${base}/devices`)
  await page.getByRole("button", { name: "Actions for Boiler room sensor" }).click()
  await page.getByRole("menuitem", { name: "Quick edit" }).click()
  const dialog = page.getByRole("dialog", { name: "Quick edit" })
  await expect(dialog.getByLabel("Device name")).toHaveValue("Boiler room sensor")

  // Someone else renames it, and the list behind the dialog shows that within seconds.
  const opened = row.draft_revision
  Object.assign(row, { name: "Boiler room west", code: "boiler-west", draft_revision: opened + 1 })
  await expect(page.getByRole("table", { includeHidden: true }).getByText("Boiler room west")).toBeVisible({ timeout: 15000 })
  await dialog.getByLabel("Tags").fill("Energy")
  await dialog.getByRole("button", { name: "Save" }).click()
  await expect(dialog.getByRole("alert")).toContainText("This device changed since you opened it")
  expect(sent[0].draft_revision).toBe(opened)
  // Their name shows, the tag typed here stays, and both are saved.
  await expect(dialog.getByLabel("Device name")).toHaveValue("Boiler room west")
  await expect(dialog.getByLabel("Tags")).toHaveValue("Energy")
  await dialog.getByRole("button", { name: "Save" }).click()
  await expect(dialog).toHaveCount(0)
  expect(sent[1]).toEqual({ name: "Boiler room west", code: "boiler-west", description: null, tags: ["Energy"], draft_revision: opened + 1 })
  expect(state.errors).toEqual([])
})

test("Export CSV writes the selected devices of every page", async ({ page }) => {
  const all = Array.from({ length: 30 }, (_, index) => ({
    ...idle,
    uuid: `22222222-2222-4222-8222-${String(index).padStart(12, "0")}`,
    code: `sensor-${index + 1}`,
    name: `Sensor ${String(index + 1).padStart(2, "0")}`,
  }))
  const state = await setup(page, { devices: all })
  await page.route("**/devices?*", (route) => {
    const params = new URL(route.request().url()).searchParams
    const size = Number(params.get("per_page") ?? 25), at = Number(params.get("page") ?? 1)
    return route.fulfill({ json: { data: all.slice((at - 1) * size, at * size), meta: { current_page: at, last_page: Math.ceil(all.length / size), total: all.length } } })
  })
  await page.setViewportSize({ width: 1280, height: 800 })
  await page.goto(`${base}/devices`)
  const table = page.getByRole("table")
  await table.getByRole("checkbox", { name: "Select Sensor 02" }).click()
  await table.getByRole("checkbox", { name: "Select Sensor 05" }).click()
  await page.getByRole("button", { name: "Next", exact: true }).click()
  await table.getByRole("checkbox", { name: "Select Sensor 28" }).click()
  await expect(page.getByText("3 devices selected")).toBeVisible()
  const download = page.waitForEvent("download")
  await page.getByRole("button", { name: "Bulk actions" }).click()
  await page.getByRole("menuitem", { name: "Export CSV" }).click()
  const csv = (await (await (await download).createReadStream()).toArray()).join("")
  expect(csv.split("\n").slice(1).map((line) => line.split(",")[1]).sort()).toEqual(["sensor-2", "sensor-28", "sensor-5"])
  expect(state.errors).toEqual([])
})

test("a command that expired in its review is prepared anew with the same value", async ({ page }) => {
  const relay = { ...profile.parameters[0], uuid: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", key: "relay", label: "Relay", data_type: "boolean", unit: null, reports_state: true, accepts_command: true }
  const applied = {
    ...detail.configurations[0],
    definition: {
      profile_canonical_json: JSON.stringify({ ...profile, parameters: [relay] }),
      mappings: [{ parameter_uuid: relay.uuid, metric: "relay", command_metric: "relay" }],
    },
  }
  const state = await setup(page, { details: { [meterId]: { ...detail, configurations: [applied] } } })
  // As the API answers: a key it knows returns the command it made, whatever became of it.
  const commands: Record<string, any>[] = []
  await page.route(`**/devices/${meterId}/commands`, (route) => {
    if (route.request().method() !== "POST") return route.fulfill({ json: { data: commands } })
    const body = route.request().postDataJSON()
    let command = commands.find((one) => one.idempotency_key === body.idempotency_key)
    if (!command) {
      command = { ...body, uuid: `command-${commands.length + 1}`, status: "prepared", actor_name: "Operator", confirmed_at: null, completed_at: null, diagnostic: null, expires_at: ago(-300), created_at: ago(0) }
      commands.unshift(command!)
    }
    return route.fulfill({ status: 201, json: { data: command } })
  })
  await page.route(`**/devices/${meterId}/commands/*/confirm`, (route) => {
    const command = commands.find((one) => route.request().url().includes(`/${one.uuid}/`))!
    if (command.status !== "prepared") return route.fulfill({ status: 409, json: { message: "Prepare a new command; this request is no longer confirmable." } })
    Object.assign(command, { status: "sent", confirmed_at: ago(0) })
    return route.fulfill({ json: { data: command } })
  })
  await page.goto(`${base}/devices/${meterId}/control`)
  await page.getByRole("combobox", { name: "Control parameter" }).click()
  await page.getByRole("option", { name: "Relay" }).click()
  await page.getByRole("switch", { name: "Proposed value" }).click()
  await page.getByRole("button", { name: "Prepare command" }).click()
  const review = page.getByRole("alertdialog", { name: "Confirm device state change?" })
  await expect(review).toBeVisible()
  // It expires while it is being reviewed.
  Object.assign(commands[0], { status: "cancelled", completed_at: ago(0), diagnostic: "The unconfirmed request expired." })
  await review.getByRole("button", { name: "Confirm and send" }).click()
  await expect(review.getByRole("alert")).toContainText("Prepare a new command")
  await review.getByRole("button", { name: "Cancel" }).click()

  await expect(page.getByRole("button", { name: "Prepare command" })).toBeEnabled()
  await page.getByRole("button", { name: "Prepare command" }).click()
  await review.getByRole("button", { name: "Confirm and send" }).click()
  await expect(review).toHaveCount(0)
  expect(commands.map((one) => one.status)).toEqual(["sent", "cancelled"])
  expect(state.errors).toEqual([])
})

test("device table selects and exports rows, hides columns, groups and filters by profile", async ({ page }) => {
  const state = await setup(page, { devices: [meter, idle, generated] })
  await page.setViewportSize({ width: 1280, height: 800 })
  await page.goto(`${base}/devices`)
  const table = page.getByRole("table")
  await expect(table.getByRole("row", { name: /Boiler room sensor/ })).toBeVisible()

  // Selection opens the bulk bar; Export CSV saves the selected rows.
  await table.getByRole("checkbox", { name: "Select Energy Meter Simulator" }).click()
  await table.getByRole("checkbox", { name: "Select Boiler room sensor" }).click()
  await expect(page.getByText("2 devices selected")).toBeVisible()
  const download = page.waitForEvent("download")
  await page.getByRole("button", { name: "Bulk actions" }).click()
  await page.getByRole("menuitem", { name: "Export CSV" }).click()
  const file = await download
  expect(file.suggestedFilename()).toMatch(/^devices-\d{4}-\d{2}-\d{2}\.csv$/)
  const csv = (await (await file.createReadStream()).toArray()).join("")
  expect(csv.split("\n")[0]).toBe("Device,Device code,Status,Last seen,Profile,Gateway")
  expect(csv).toContain("Energy Meter Simulator,sim-energy-meter,Online")
  expect(csv).toContain(`Boiler room sensor,${generated.code},Online`)
  await page.getByRole("button", { name: "Clear selection" }).click()
  await expect(page.getByText("2 devices selected")).toHaveCount(0)
  await expect(page.getByRole("button", { name: "Bulk actions" })).toHaveCount(0)

  // The column manager hides Gateway and remembers it after a reload.
  await page.getByRole("button", { name: "Columns" }).click()
  await page.getByRole("menuitemcheckbox", { name: "Gateway" }).click()
  await page.keyboard.press("Escape")
  await expect(table.getByRole("columnheader", { name: "Gateway" })).toHaveCount(0)
  await page.reload()
  await expect(table.getByRole("row", { name: /Boiler room sensor/ })).toBeVisible()
  await expect(table.getByRole("columnheader", { name: "Gateway" })).toHaveCount(0)

  // Grouping by profile puts both metered devices under one header.
  await page.getByRole("combobox", { name: "Group by" }).click()
  await page.getByRole("option", { name: "Profile" }).click()
  const group = table.getByRole("button", { name: /Three-phase Energy Meter/ })
  await expect(group).toContainText("2 devices")
  await expect(table.getByRole("button", { name: /No profile/ })).toContainText("1 device")
  await group.click()
  await expect(table.getByRole("row", { name: /Boiler room sensor/ })).toHaveCount(0)
  await group.click()
  // A group's box selects its rows and nothing else.
  await table.getByRole("checkbox", { name: "Select Three-phase Energy Meter" }).click()
  await expect(page.getByText("2 devices selected")).toBeVisible()
  await expect(table.getByRole("checkbox", { name: "Select D1" })).not.toBeChecked()
  await page.getByRole("button", { name: "Clear selection" }).click()
  // Descending keeps devices without a profile last.
  await page.getByRole("combobox", { name: "Group order" }).click()
  await page.getByRole("option", { name: "Descending" }).click()
  await expect(table.locator("[data-slot=data-table-group]").last()).toContainText("No profile")

  // A profile filter goes to the URL and shows as a removable chip.
  await page.getByRole("button", { name: "Filters" }).click()
  await page.getByRole("combobox", { name: "Profile" }).click()
  await page.getByRole("option", { name: "Three-phase Energy Meter" }).click()
  await expect(page).toHaveURL(new RegExp(`profile=${profileId}`))
  // The picker closes and hands focus back first; then Escape closes Filters.
  await expect(page.getByRole("combobox", { name: "Profile", exact: true })).toBeFocused()
  await page.keyboard.press("Escape")
  const chips = page.getByRole("group", { name: "Active filters" })
  await expect(chips).toContainText("Profile: Three-phase Energy Meter")
  // Closing Filters returns focus to its icon button, which names itself in a tooltip until Escape.
  await expect(page.getByRole("button", { name: "Filters, 1 active" })).toBeFocused()
  await page.keyboard.press("Escape")
  await expect(page.getByRole("tooltip")).toHaveCount(0)
  await expect(page.getByRole("status").filter({ hasText: "2 devices match" })).toBeVisible()
  await expect(table.getByRole("row", { name: /D1/ })).toHaveCount(0)
  await axe(page)
  await chips.getByRole("button", { name: "Remove Profile filter" }).click()
  await expect(page).not.toHaveURL(/profile=/)
  await expect(table.getByRole("row", { name: /D1/ })).toBeVisible()
  expect(state.errors).toEqual([])
})

test("phone cards keep row actions, selection and sorting", async ({ page }) => {
  const state = await setup(page, { devices: [meter, idle, generated], serverSort: true })
  await page.setViewportSize({ width: 375, height: 812 })
  await page.goto(`${base}/devices`)
  const cards = page.getByRole("list", { name: "Devices" })
  const card = cards.getByRole("listitem").filter({ hasText: "Boiler room sensor" })
  await expect(card).toBeVisible()

  // The ⋯ menu sits above the card's row link, so it opens instead of the device.
  await card.getByRole("button", { name: "Actions for Boiler room sensor" }).click()
  await expect(page.getByRole("menuitem", { name: "Command log" })).toBeVisible()
  await page.keyboard.press("Escape")
  await expect(page).toHaveURL(`${base}/devices`)

  // Card checkboxes and Select all open the bulk bar, as the table's do.
  await card.getByRole("checkbox", { name: "Select Boiler room sensor" }).click()
  await expect(page.getByText("1 device selected")).toBeVisible()
  await page.getByText("Select all", { exact: true }).click()
  await expect(page.getByText("3 devices selected")).toBeVisible()
  await expect(page.getByRole("button", { name: "Bulk actions" })).toBeVisible()
  await page.getByRole("button", { name: "Clear selection" }).click()
  await expect(page.getByText("3 devices selected")).toHaveCount(0)

  // Phones have no column headers, so the toolbar sorts instead.
  await page.getByRole("button", { name: /^Sort: Device/ }).click()
  await page.getByRole("menuitemradio", { name: "Descending" }).click()
  await expect(page).toHaveURL(/sort=-name/)
  await expect(cards.getByRole("listitem").first()).toContainText("Energy Meter Simulator")
  await expect
    .poll(() => page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth))
    .toBe(true)
  expect(state.errors).toEqual([])
})

test("device headers sort on the server and keep the sort in the address", async ({ page }) => {
  const state = await setup(page, { devices: [meter, idle, generated], serverSort: true })
  await page.setViewportSize({ width: 1280, height: 800 })
  await page.goto(`${base}/devices`)
  const table = page.getByRole("table")
  const first = table.getByRole("row").nth(1)
  await expect(table.getByRole("columnheader", { name: "Device", exact: true })).toHaveAttribute("aria-sort", "ascending")
  await expect(first).toContainText("Boiler room sensor")

  // Oldest first, then newest first; a device never seen stays at the end.
  await table.getByRole("button", { name: "Last seen" }).click()
  await expect(page).toHaveURL(/sort=last_seen/)
  await expect(table.getByRole("columnheader", { name: "Last seen" })).toHaveAttribute("aria-sort", "ascending")
  await expect(first).toContainText("Boiler room sensor")
  await expect(table.getByRole("row").last()).toContainText("testing-d1")
  await table.getByRole("button", { name: "Last seen" }).click()
  await expect(page).toHaveURL(/sort=-last_seen/)
  await expect(first).toContainText("Energy Meter Simulator")
  await expect(table.getByRole("row").last()).toContainText("testing-d1")
  expect(state.sorts.slice(-2)).toEqual(["last_seen", "-last_seen"])

  // Name ascending is the default, so it leaves the address.
  await table.getByRole("button", { name: "Device", exact: true }).click()
  await expect(page).not.toHaveURL(/sort=/)
  await expect(first).toContainText("Boiler room sensor")
  expect(state.errors).toEqual([])
})

test("device overview explains unavailable live values and groups repeated alerts", async ({ page }, info) => {
  const episode = (n: number, condition: "active" | "cleared", seconds: number) => ({
    uuid: `alert-${n}`,
    workflow_uuid: condition === "active" ? "wf-door" : "wf-fence",
    workflow_name: condition === "active" ? "Door open" : "Demo boundary",
    operation_uuid: "op-1",
    device_uuid: meterId,
    device_name: meter.name,
    episode: n,
    condition,
    activated_at: ago(seconds + 60),
    cleared_at: condition === "cleared" ? ago(seconds) : null,
    acknowledged_at: null,
    may_acknowledge: true,
    acknowledged_by: null,
    acknowledged_by_name: null,
    assignee: null,
    assigned_at: null,
    execution_stopped_reason: null,
  })
  const state = await setup(page, {
    details: { [meterId]: { ...detail, presence: "online", last_seen_at: ago(5 * 86400) } },
    latest: "unavailable",
    alerts: [
      episode(6, "active", 600),
      ...[5, 4, 3, 2, 1].map((n) => episode(n, "cleared", (6 - n) * 86400)),
    ],
  })
  await page.setViewportSize({ width: 1280, height: 900 })
  await page.goto(`${base}/devices/${meterId}`)
  await expect(page.getByRole("status").filter({ hasText: "Live values are unavailable right now." })).toHaveText(
    "Live values are unavailable right now. Last reading 5 d ago.",
  )
  await expect(page.getByText("Online · no recent data")).toBeVisible()
  await expect(page.getByText("Action needs attention")).toHaveCount(0)
  await expect(page.getByText("Waiting for the first reading")).toHaveCount(0)

  await page.getByRole("button", { name: "All details" }).click()
  const summary = page.getByRole("dialog", { name: "Energy Meter Simulator" })
  await expect(summary.getByText("Up to date (revision 1)")).toBeVisible()
  await expect(summary.getByText(/requested 1/)).toHaveCount(0)
  await summary.getByText("Up to date (revision 1)").focus()
  await expect(page.getByRole("tooltip")).toContainText("Requested revision 1 · Applied revision 1 · Last working revision 1")
  await page.keyboard.press("Escape")
  await expect(page.getByRole("tooltip")).toHaveCount(0)
  await page.keyboard.press("Escape")
  await expect(summary).toHaveCount(0)

  const activity = panel(page.locator("main"), "Activity")
  await expect(activity.getByText("1 active")).toBeVisible()
  await expect(activity.getByRole("link", { name: "Demo boundary" })).toHaveCount(1)
  await expect(activity.getByRole("link", { name: "Demo boundary" })).toHaveAttribute(
    "href",
    `${base}/alerts?device=${meterId}&workflow=wf-fence`,
  )
  await expect(activity.getByRole("listitem").filter({ hasText: "Demo boundary" })).toContainText(
    "5 occurrences · last cleared 1 d ago",
  )
  await expect(activity.getByRole("link", { name: "Door open" })).toHaveAttribute("href", `${base}/alerts/alert-6`)
  await expect(activity.getByRole("listitem").filter({ hasText: "Door open" })).toContainText("1 occurrence · active since 11 min ago")
  await expect(activity.getByRole("link", { name: "All alerts" })).toHaveAttribute("href", `${base}/alerts?device=${meterId}`)
  await axe(page)
  await page.screenshot({ path: info.outputPath("overview-unavailable.png") })
  await fitsPhone(page)
  expect(state.errors).toEqual([])
})

const trackerId = "12121212-1212-4212-8212-121212121212"
const trackerConfiguration = "45454545-4545-4545-8545-454545454545"
/** A GPS tracker 2 min after its last fix, with the given saved location bindings. */
async function trackerSetup(page: Page, bindings: Record<string, any>[] = []) {
  const tracker = {
    ...detail,
    uuid: trackerId,
    code: "gps-demo-tracker",
    name: "GPS Demo Tracker",
    desired_configuration_uuid: trackerConfiguration,
    applied_configuration_uuid: trackerConfiguration,
    last_applied_configuration_uuid: trackerConfiguration,
    profile: { uuid: profileId, name: "GPS tracker", revision: 1 },
    configurations: [
      {
        ...detail.configurations[0],
        uuid: trackerConfiguration,
        profile_name: "GPS tracker",
        definition: { profile_canonical_json: JSON.stringify(gpsProfile), mappings: [] },
      },
    ],
  }
  const values: Record<string, number> = {
    "location.latitude": 51.0447,
    "location.longitude": -114.0719,
    "location.accuracy": 4,
  }
  return setup(page, {
    details: { [trackerId]: tracker },
    history: "empty",
    bindings,
    latest: () =>
      gpsProfile.parameters.map((p) => ({
        parameter_uuid: p.uuid,
        key: p.key,
        label: p.label,
        data_type: p.data_type,
        unit: p.unit,
        value: values[p.key],
        quality: "good",
        observed_at: ago(120),
        received_at: ago(119),
        historical: false,
      })),
  })
}

test("GPS tracker overview shows its last position and age on a map", async ({ page }, info) => {
  const state = await trackerSetup(page)
  await page.setViewportSize({ width: 1280, height: 1000 })
  await page.goto(`${base}/devices/${trackerId}`)
  const location = panel(page.locator("main"), "Location")
  await expect(location.getByText("Last position 2 min ago")).toBeVisible()
  await expect(location.getByText("51.04470, -114.07190 · ±4 m")).toBeVisible()
  await expect(page.getByRole("button", { name: "GPS Demo Tracker: unknown" })).toBeVisible()
  await expect(page.getByRole("heading", { name: "Latest measurements" })).toBeVisible()
  await page.screenshot({ path: info.outputPath("overview-gps.png") })
  expect(state.errors).toEqual([])
})

test("a GPS tracker's suggested location saves as its binding and can be edited", async ({ page }, info) => {
  const [latitude, longitude, accuracy] = gpsProfile.parameters.map((p) => p.uuid)
  const state = await trackerSetup(page)
  await page.setViewportSize({ width: 1280, height: 1000 })
  await page.goto(`${base}/devices/${trackerId}`)
  const summary = panel(page.locator("main"), "Location")
  await expect(summary.getByText("Not saved as this device's location")).toBeVisible()
  await expect(summary.getByText("Dashboard maps and geofences need a saved location.")).toBeVisible()
  await summary.getByRole("button", { name: "Save location", exact: true }).click()
  await expect.poll(() => state.savedBindings).toEqual([
    {
      revision: 0,
      configuration_uuid: trackerConfiguration,
      latitude_parameter_uuid: latitude,
      longitude_parameter_uuid: longitude,
      accuracy_parameter_uuid: accuracy,
      max_age_seconds: 90,
      max_future_skew_seconds: 5,
      allow_unknown_accuracy: true,
    },
  ])
  await expect(page.getByText("Location saved. Dashboard maps and geofences can use it now.")).toBeVisible()
  await expect(summary.getByText("Not saved as this device's location")).toHaveCount(0)
  await summary.getByRole("button", { name: "Edit", exact: true }).click()
  const sheet = page.getByRole("dialog", { name: "Edit location" })
  await expect(sheet.getByRole("combobox", { name: "Latitude" })).toHaveText("Latitude · location.latitude (deg)")
  await expect(sheet.getByText("No unsaved changes")).toBeVisible()
  await sheet.getByRole("combobox", { name: "Accuracy" }).click()
  await page.getByRole("option", { name: "No accuracy parameter", exact: true }).click()
  await sheet.getByLabel("Maximum age (seconds)").fill("0")
  await expect(sheet.getByText("Enter whole seconds from 1 to 86,400.")).toBeVisible()
  await expect(sheet.getByRole("button", { name: "Save location" })).toBeDisabled()
  await sheet.getByLabel("Maximum age (seconds)").fill("300")
  await axe(page)
  await page.screenshot({ path: info.outputPath("location-sheet.png") })
  await sheet.getByRole("button", { name: "Save location" }).click()
  await expect(sheet).toHaveCount(0)
  expect(state.savedBindings.at(-1)).toMatchObject({ revision: 1, accuracy_parameter_uuid: null, max_age_seconds: 300 })
  expect(state.errors).toEqual([])
})

test("the location card offers no setup without device management", async ({ page }) => {
  const state = await trackerSetup(page)
  await page.route("**/api/v1/organizations/*/context", (route) =>
    route.fulfill({
      json: { data: { uuid: org, name: "Acme", slug: "acme", capabilities: { devices: { view: true, manage: false } } } },
    }),
  )
  await page.goto(`${base}/devices/${trackerId}`)
  const summary = panel(page.locator("main"), "Location")
  await expect(summary.getByText("Not saved as this device's location")).toBeVisible()
  await expect(summary.getByRole("button", { name: "Save location" })).toHaveCount(0)
  await expect(summary.getByRole("button", { name: "Edit", exact: true })).toHaveCount(0)
  expect(state.errors).toEqual([])
})

test("history explains failures and jumps to the latest data", async ({ page }, info) => {
  const quiet = { ...detail, presence: "offline", last_seen_at: ago(5 * 86400) }
  const state = await setup(page, { details: { [meterId]: quiet }, history: "unavailable" })
  await page.goto(`${base}/devices/${meterId}/history`)
  const failure = page.getByRole("alert").filter({ hasText: "History couldn't be loaded" })
  await expect(failure).toContainText("The device runtime is unavailable.")
  await expect(page.getByText("No measurements in this range")).toHaveCount(0)
  await expect(page.getByText(/retention cannot restore/)).toHaveCount(0)
  await expect(failure.getByRole("button", { name: "Retry" })).toBeVisible()
  await page.screenshot({ path: info.outputPath("history-failure.png") })
  expect(state.errors).toEqual([])
})

test("the assistant sees the device and the period its history shows", async ({ page }) => {
  await setup(page)
  await mockAssistant(page, { readings: { enabled: true, may_change: false } })
  await page.goto(`${base}/devices/${meterId}/history`)
  const panel = await openAssistant(page)
  await expect(panel.getByRole("button", { name: "Sees Energy Meter Simulator · Last 24 hours" })).toBeVisible()
  // The period belongs to the history: another tab has none.
  await page.getByRole("tab", { name: "Overview" }).click()
  await expect(panel.getByRole("button", { name: "Sees Energy Meter Simulator", exact: true })).toBeVisible()
  await page.getByRole("link", { name: "Devices", exact: true }).first().click()
  await expect(panel.getByRole("button", { name: "Sees which page you are on" })).toBeVisible()
})

test("an empty history range offers the latest data instead of retention advice", async ({ page }, info) => {
  const lastSeen = ago(5 * 86400)
  const quiet = { ...detail, presence: "offline", last_seen_at: lastSeen }
  const state = await setup(page, { details: { [meterId]: quiet }, history: "empty" })
  await page.goto(`${base}/devices/${meterId}/history`)
  await expect(page.getByText("No measurements in this range")).toBeVisible()
  await expect(page.getByText("The device last reported 5 d ago, before this range starts.")).toBeVisible()
  await expect(page.getByText(/retention cannot restore/)).toHaveCount(0)
  await axe(page)
  await page.screenshot({ path: info.outputPath("history-empty.png") })
  await page.getByRole("button", { name: "Jump to latest data" }).click()
  await expect.poll(() => state.history.at(-1)?.get("to")).toBe(
    new Date(Date.parse(lastSeen) + 60_000).toISOString(),
  )
  const request = state.history.at(-1)!
  expect(Date.parse(request.get("to")!) - Date.parse(request.get("from")!)).toBe(24 * 3600_000)
  await expect(page.getByRole("combobox", { name: "Time range" })).toHaveText("Custom range")
  await expect(page.getByLabel("To", { exact: true })).not.toHaveValue("")
  expect(state.errors).toEqual([])
})

// The device page's Firmware menu (spec 027 US3): connection settings and full kits carry
// credentials, so they are offered for direct devices to people with connection rights.
const emptyZip = "UEsFBgAAAAAAAAAAAAAAAAAAAAAAAA=="

async function firmware(page: Page, { connections = true } = {}) {
  const state = { calls: [] as string[], kits: [] as unknown[], provisioned: false }
  const context = {
    uuid: org, name: "Acme", slug: "acme",
    capabilities: { devices: { view: true, manage: true, connections, activate: true, command: true } },
  }
  // Registered after setup(), so these answer first.
  await page.route("**/api/**", async (route) => {
    const request = route.request(),
      path = new URL(request.url()).pathname
    const json = (data: unknown) => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(data) })
    if (path === "/api/v1/me")
      return json({ data: { id: 1, name: "Operator", email: "operator@example.test", email_verified_at: "2026-01-01", capabilities: { platform_administration: false }, organizations: [context] } })
    if (path.endsWith("/context")) return json({ data: context })
    if (path.endsWith("/firmware/targets"))
      return json({ data: [
        { id: "linux", name: "Linux or macOS", kind: "built", roles: ["direct", "gateway"], toolchain: "CMake 3.31, GCC 13 (ubuntu-24.04 runner)" },
        { id: "stm32", name: "STM32", kind: "ai_assisted", roles: ["direct", "gateway"], toolchain: null },
      ] })
    if (path.endsWith(`/devices/${meterId}/onboarding/provision`)) {
      state.calls.push("provision")
      state.provisioned = true
      return json({ data: { mode: "direct", provisioned: true, diagnostic: null } })
    }
    if (path.endsWith(`/devices/${meterId}/onboarding`))
      return json({ data: { uuid: "c0c0c0c0-c0c0-4c0c-8c0c-c0c0c0c0c0c0", mode: "direct", source_device_id: "meter", provisioned: state.provisioned, diagnostic: null, broker_url: "ssl://mqtt.example.test:8883", device: detail, gateway, candidate: null, artifact: null } })
    if (path.endsWith(`/devices/${meterId}/connection-settings`)) {
      state.calls.push("connection-settings")
      return json({ data: { filename: "sim-energy-meter-connection-settings.zip", manifest: null, archive_base64: emptyZip } })
    }
    if (path.endsWith(`/devices/${meterId}/firmware-kit`)) {
      state.calls.push("firmware-kit")
      state.kits.push(request.postDataJSON())
      return json({ data: { filename: "sim-energy-meter-linux-firmware-kit.zip", manifest: null, archive_base64: emptyZip } })
    }
    return route.fallback()
  })
  return state
}

test("a direct device's Firmware menu provisions first, then saves its settings or a full kit", async ({ page }) => {
  const state = await setup(page)
  const calls = await firmware(page)
  await page.goto(`${base}/devices/${meterId}`)
  await page.getByRole("button", { name: "Device actions" }).click()
  await expect(page.getByRole("menu").getByText("Firmware", { exact: true })).toBeVisible()
  const settings = page.waitForEvent("download")
  await page.getByRole("menuitem", { name: "Download settings" }).click()
  expect((await settings).suggestedFilename()).toBe("sim-energy-meter-connection-settings.zip")
  expect(calls.calls).toEqual(["provision", "connection-settings"])

  // Three actions from the device page: open the menu, choose the kit and a target, download.
  await page.getByRole("button", { name: "Device actions" }).click()
  await page.getByRole("menuitem", { name: "Download firmware kit…" }).click()
  const dialog = page.getByRole("dialog", { name: "Download firmware kit" })
  await dialog.getByRole("combobox", { name: "Microcontroller or platform" }).click()
  await expect(page.getByRole("option", { name: "STM32 · no tested example" })).toBeVisible()
  await page.getByRole("option", { name: "Linux or macOS" }).click()
  await axe(page)
  const kit = page.waitForEvent("download")
  await dialog.getByRole("button", { name: "Download firmware kit" }).click()
  expect((await kit).suggestedFilename()).toBe("sim-energy-meter-linux-firmware-kit.zip")
  expect(calls.kits).toEqual([{ target: "linux" }])
  await expect(dialog).toHaveCount(0)
  expect(state.errors).toEqual([])
})

test("people without connection rights see no Firmware menu", async ({ page }) => {
  const state = await setup(page)
  const calls = await firmware(page, { connections: false })
  await page.goto(`${base}/devices/${meterId}`)
  await page.getByRole("button", { name: "Device actions" }).click()
  await expect(page.getByRole("menuitem", { name: "Edit details" })).toBeVisible()
  await expect(page.getByRole("menuitem", { name: "Download settings" })).toHaveCount(0)
  await expect(page.getByRole("menuitem", { name: "Download firmware kit…" })).toHaveCount(0)
  expect(calls.calls).toEqual([])
  expect(state.errors).toEqual([])
})

test("an offline device shows why, its connectivity, its gateway's alert and the Offline alert filter (spec 018)", async ({ page }) => {
  const gatewayAlert = {
    uuid: "a0000000-0000-4000-8000-000000000012",
    kind: "gateway_offline",
    cause: "death_certificate",
    since: ago(600),
    subject: { type: "gateway", uuid: gatewayId, name: gateway.name },
  }
  const offlineMeter = { ...meter, presence: "offline", diagnostic: `Offline because gateway ${gateway.name} is offline.`, offline_alert: gatewayAlert }
  const offlineAlert = {
    uuid: gatewayAlert.uuid,
    kind: "gateway_offline",
    severity: "warning",
    workflow_uuid: null,
    workflow_name: null,
    operation_uuid: null,
    device_uuid: null,
    device_name: null,
    subject: gatewayAlert.subject,
    devices: [{ uuid: meterId, name: meter.name }],
    devices_total: 1,
    episode: 1,
    condition: "active",
    activated_at: ago(480),
    cleared_at: null,
    acknowledged_at: null,
    may_acknowledge: true,
    acknowledged_by: null,
    acknowledged_by_name: null,
    assignee: null,
    assigned_at: null,
    execution_stopped_reason: null,
    cause: "death_certificate",
    stopped_reason: null,
  }
  const state = await setup(page, {
    devices: [offlineMeter, idle],
    details: { [meterId]: { ...detail, ...offlineMeter } },
    gateways: [{ ...gateway, presence: "offline", offline_alert: gatewayAlert }],
    alerts: [offlineAlert],
    connectivity: {
      ...monitored,
      state: { ...monitored.state, state: "offline", last_heard_at: ago(600), last_observed_at: ago(602), suppressed_by_gateway: true },
      alert: gatewayAlert,
    },
  })
  await page.setViewportSize({ width: 375, height: 812 })
  await page.goto(`${base}/devices/${meterId}`)
  // One notice says why, for how long, and leads to the alert and to how it is judged.
  const offline = page.getByRole("alert").filter({ hasText: "because gateway Simulator gateway is offline" })
  await expect(offline).toHaveCount(1)
  await expect(offline).toContainText("Offline for 10 min because gateway Simulator gateway is offline")
  await expect(offline).toContainText("It usually reports about every 1 min.")
  await expect(offline.getByRole("link", { name: "Open the alert" })).toHaveAttribute("href", `${base}/alerts/${gatewayAlert.uuid}`)
  await expect(page.getByText("Device needs attention")).toHaveCount(0)
  // The device's own alerts group the gateway's episode under its kind and gateway.
  await expect(panel(page.locator("main"), "Activity").getByRole("link", { name: "Gateway offline — Simulator gateway" })).toHaveAttribute(
    "href",
    `${base}/alerts/${gatewayAlert.uuid}`,
  )
  await expect
    .poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    .toBe(true)
  await axe(page)
  await offline.getByRole("link", { name: "Offline detection" }).click()
  await expect(page).toHaveURL(`${base}/devices/${meterId}/connectivity`)
  const connectivity = panel(page.locator("main"), "Offline detection")
  await expect(connectivity.getByText("Offline", { exact: true })).toBeVisible()
  await expect(connectivity.getByRole("link", { name: "Offline because gateway Simulator gateway is offline" })).toHaveAttribute(
    "href",
    `${base}/alerts/${gatewayAlert.uuid}`,
  )
  await expect(connectivity.getByText("About 1 min")).toBeVisible()
  await expect(connectivity.getByText("15 min (automatic)")).toBeVisible()
  await expect(connectivity.getByText("Automatic: 3 × reporting interval + poll interval, at least 15 min")).toBeVisible()
  await expect(connectivity.getByText("Not polled")).toBeVisible()
  await expect(connectivity.getByText("Stays connected")).toBeVisible()
  await expect
    .poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    .toBe(true)
  await axe(page)

  // The directory lists it under Offline alert, and its status explains why on hover.
  await page.setViewportSize({ width: 1280, height: 800 })
  await page.goto(`${base}/devices?status=offline_alert`)
  const table = page.getByRole("table")
  await expect(table.getByRole("row", { name: /Energy Meter Simulator/ })).toBeVisible()
  await expect(table.getByRole("row", { name: /D1/ })).toHaveCount(0)
  await expect(page.getByRole("group", { name: "Active filters" })).toContainText("Status: Offline alert")
  await table.getByRole("row", { name: /Energy Meter Simulator/ }).getByText("Offline", { exact: true }).focus()
  await expect(page.getByRole("tooltip")).toContainText("Offline because gateway Simulator gateway is offline")
  await page.keyboard.press("Escape")

  // The gateway page names its open alert.
  await page.goto(`${base}/gateways/${gatewayId}`)
  const notice = page.getByRole("alert").filter({ hasText: "Gateway offline" })
  await expect(notice).toContainText("Death certificate.")
  await expect(notice.getByRole("link", { name: "Open the alert" })).toHaveAttribute("href", `${base}/alerts/${gatewayAlert.uuid}`)
  await axe(page)
  expect(state.errors).toEqual([])
})

test("an adapter device's connectivity is locked to connects to report and shows its adapter restarting", async ({ page }) => {
  const state = await setup(page, {
    details: { [meterId]: { ...detail, presence: "unknown", diagnostic: "Adapter restarting; waiting for it to reconnect." } },
    connectivity: {
      ...monitored,
      effective: { ...monitored.effective, style: "connects_to_report", poll_interval_seconds: 300 },
      inherited_from: { ...monitored.inherited_from, style: "adapter" },
      style_locked: { reason: "adapter" },
      state: { ...monitored.state, state: "interrupted", interruption: "adapter", reporting_interval_seconds: 120, poll_interval_seconds: 300 },
    },
  })
  await page.setViewportSize({ width: 375, height: 812 })
  await page.goto(`${base}/devices/${meterId}`)
  await expect(page.getByRole("alert").filter({ hasText: "Adapter restarting" })).toBeVisible()
  await page.getByRole("tab", { name: "Connectivity" }).click()
  const connectivity = panel(page.locator("main"), "Offline detection")
  await expect(connectivity.getByText("Adapter restarting")).toBeVisible()
  await expect(connectivity.getByText(/Its adapter is not running/)).toBeVisible()
  await expect(connectivity.getByText("Connects to report")).toBeVisible()
  await expect(connectivity.getByText("A data source feeds this device, so only silence counts")).toBeVisible()
  await expect(connectivity.getByText("5 min", { exact: true })).toBeVisible()
  await axe(page)
  expect(state.errors).toEqual([])
})

test("a reading says its quality and its own age only when they differ from the rest", async ({ page }) => {
  const now = Date.now()
  const [first, second, third] = JSON.parse(detail.configurations[0]!.definition.profile_canonical_json).parameters
  const reading = (p: any, extra: Record<string, unknown>) => ({
    parameter_uuid: p.uuid, key: p.key, label: p.label, data_type: p.data_type, unit: p.unit, value: 230, quality: "good",
    observed_at: new Date(now - 5000).toISOString(), received_at: new Date(now - 4000).toISOString(), historical: false, ...extra,
  })
  const bad = { quality: "bad", diagnostic: "No communication with the device" }
  let all = false
  const state = await setup(page, {
    latest: () =>
      all
        ? [first, second, third].map((p) => reading(p, bad))
        : [reading(first, {}), reading(second, bad), reading(third, { observed_at: ago(7200) })],
  })
  await page.goto(`${base}/devices/${meterId}`)
  const rows = page.getByRole("table").first().getByRole("row")
  await expect(rows.nth(1)).toContainText(first.label)
  await expect(rows.nth(1).locator("time, [data-slot=status-mark]")).toHaveCount(0)
  await expect(rows.nth(2).getByText("Bad", { exact: true })).toBeVisible()
  await expect(rows.nth(2)).toContainText("No communication with the device")
  await expect(rows.nth(2).locator("time")).toHaveCount(0)
  await expect(rows.nth(3).getByText("2 h ago")).toBeVisible()
  await axe(page)

  // One reason behind every reading is said once, in the header.
  all = true
  await page.reload()
  await expect(rows.nth(1)).toContainText(first.label)
  await expect(page.getByText("No communication with the device")).toHaveCount(1)
  await expect(page.getByRole("table").first()).not.toContainText("No communication with the device")
  // On a phone a wide value still clears the pinned row actions.
  await page.setViewportSize({ width: 375, height: 812 })
  const value = (await rows.nth(1).getByText("230.0", { exact: false }).boundingBox())!
  const action = (await rows.nth(1).getByRole("button").first().boundingBox())!
  expect(value.x + value.width).toBeLessThanOrEqual(action.x)
  expect(state.errors).toEqual([])
})

test("a reading's thresholds that do not load say so and offer to try again", async ({ page }) => {
  const state = await setup(page)
  let refused = true
  await page.route(`**/api/v1/organizations/${org}/context`, (route) =>
    route.fulfill({ json: { data: { uuid: org, name: "Acme", slug: "acme", capabilities: { devices: { view: true, manage: true }, thresholds: { manage: true } } } } }),
  )
  await page.route(`**/api/v1/organizations/${org}/thresholds?*`, (route) =>
    refused ? route.fulfill({ status: 500, json: { message: "Server Error" } }) : route.fulfill({ json: { data: [] } }),
  )
  await page.goto(`${base}/devices/${meterId}`)
  await page.getByRole("button", { name: /^Set thresholds for / }).first().click()
  const sheet = page.getByRole("dialog")
  await expect(sheet.getByText("Could not load the thresholds")).toBeVisible({ timeout: 15_000 })
  refused = false
  await sheet.getByRole("button", { name: "Try again" }).click()
  await expect(sheet.getByRole("button", { name: "Save thresholds" })).toBeVisible()
  expect(state.errors).toEqual([])
})

test("a reading's thresholds are set from its row, before it first reports too, and returned to the profile", async ({ page }) => {
  const [first, second] = profile.parameters
  // Only the first reading has reported.
  const state = await setup(page, {
    latest: () => [
      { parameter_uuid: first.uuid, key: first.key, label: `${first.label} at the incoming supply`, data_type: first.data_type, unit: first.unit, value: 230, quality: "good", observed_at: ago(3), received_at: ago(3), historical: false },
    ],
  })
  const definition = {
    ranges: [
      { key: "r1", from: null, label: "Usual", level: "normal", alert: false },
      { key: "r2", from: 240, label: "High", level: "warning", alert: false },
    ],
  }
  const stored = (parameter: typeof first, device: string | null) => ({
    uuid: device ? "own-set" : "profile-set", profile_uuid: profileId, parameter_uuid: parameter.uuid, parameter_key: parameter.key, parameter_label: parameter.label,
    device_uuid: device, kind: "numeric", unit: parameter.unit, unit_changed: false, parameter_removed: false, definition, recipients: [], notify_on_clear: true, revision: 1,
    updated_at: ago(60), updated_by: null,
  })
  let sets = [stored(first, null)]
  const saves: Record<string, any>[] = []
  const removed: string[] = []
  await page.route(`**/api/v1/organizations/${org}/context`, (route) =>
    route.fulfill({ json: { data: { uuid: org, name: "Acme", slug: "acme", capabilities: { devices: { view: true, manage: true }, thresholds: { manage: true } } } } }),
  )
  await page.route(`**/api/v1/organizations/${org}/thresholds**`, (route) => {
    const request = route.request()
    if (request.method() === "PUT") {
      const body = request.postDataJSON()
      saves.push(body)
      const own = stored(profile.parameters.find((one) => one.uuid === body.parameter)!, body.device)
      sets = [...sets, own]
      return route.fulfill({ json: { data: own } })
    }
    if (request.method() === "DELETE") {
      removed.push(new URL(request.url()).pathname.split("/").at(-1)!)
      sets = sets.filter((set) => !set.device_uuid)
      return route.fulfill({ status: 204 })
    }
    if (!new URL(request.url()).pathname.endsWith("/effective")) return route.fulfill({ json: { data: sets } })
    // The device's own set wins over the profile's.
    const effective = new Map(sets.map((set) => [set.parameter_uuid, { ...set, set_uuid: set.uuid, source: set.device_uuid ? "device" : "profile" }]))
    return route.fulfill({ json: { data: [{ device_uuid: meterId, thresholds: [...effective.values()] }] } })
  })
  await page.goto(`${base}/devices/${meterId}`)

  const table = page.getByRole("table").first()
  await expect(table.getByRole("row", { name: new RegExp(first.label) })).toContainText("Usual")
  await expect(page.getByRole("heading", { name: "Thresholds" })).toHaveCount(0)
  // A reading that has not reported is listed for its thresholds; a counter has none.
  const waiting = table.getByRole("row", { name: new RegExp(second.label) })
  await expect(waiting).toContainText("No reading yet")
  await expect(table.getByRole("row", { name: /Imported energy/ })).toHaveCount(0)
  await axe(page)
  await waiting.getByRole("button", { name: `Set thresholds for ${second.label}` }).click()
  await expect(page.getByRole("dialog", { name: `${second.label} on Energy Meter Simulator` })).toContainText("None set yet")
  await page.getByRole("dialog").getByRole("button", { name: "Cancel" }).click()

  await table.getByRole("button", { name: `Set thresholds for ${first.label}` }).click()
  const sheet = page.getByRole("dialog", { name: `${first.label} on Energy Meter Simulator` })
  await expect(sheet).toContainText("Follows Three-phase Energy Meter now")
  await expect(sheet.getByRole("link", { name: "Thresholds of every Three-phase Energy Meter" })).toBeVisible()
  await axe(page)
  await sheet.getByRole("button", { name: "Save thresholds" }).click()
  await expect(sheet).toBeHidden()
  expect(saves).toMatchObject([{ profile: profileId, parameter: first.uuid, device: meterId, revision: 0 }])
  await expect(table.getByRole("row", { name: new RegExp(first.label) })).toContainText("This device’s own values")

  // On a phone the table is wider than the page: the action stays on screen and leaves the value in view.
  await page.setViewportSize({ width: 375, height: 812 })
  const change = table.getByRole("button", { name: `Change thresholds for ${first.label}` })
  const box = (await change.boundingBox())!
  expect(box.x + box.width).toBeLessThanOrEqual(375)
  const value = (await table.getByRole("row", { name: new RegExp(first.label) }).getByRole("cell").nth(1).boundingBox())!
  expect(value.x + value.width).toBeLessThanOrEqual(box.x)
  await axe(page)
  await change.click()
  await sheet.getByRole("button", { name: "Follow the profile" }).click()
  await page.getByRole("alertdialog").getByRole("button", { name: "Follow the profile" }).click()
  await expect(sheet).toBeHidden()
  expect(removed).toEqual(["own-set"])
  await expect(table.getByRole("button", { name: `Set thresholds for ${first.label}` })).toBeVisible()
  expect(state.errors).toEqual([])
})

test("selected devices are placed, or moved from where they are, in one change", async ({ page }) => {
  const hall = { uuid: "00000000-0000-4000-8000-000000000002", name: "North hall", path: "RiversidePlant/NorthHall" }
  const all = [1, 2, 3].map((n) => ({
    ...idle, uuid: `22222222-2222-4222-8222-${String(n).padStart(12, "0")}`, code: `sensor-${n}`, name: `Sensor ${n}`, entity: n === 3 ? hall : null,
  }))
  const state = await setup(page, { devices: all })
  const plant = { uuid: "00000000-0000-4000-8000-000000000001", name: "Riverside plant", path_name: "RiversidePlant", path: "RiversidePlant", depth: 0, type: { key: "site", name: "Site" }, parent_uuid: null, children_count: 1, archived_at: null }
  const capabilities = { devices: { view: true, manage: true }, entities: { view: true, manage: true } }
  await page.route("**/api/v1/me", (route) => route.fulfill({ json: { data: { id: 1, name: "Operator", email: "operator@example.test", email_verified_at: "2026-01-01", capabilities: { platform_administration: false }, organizations: [{ uuid: org, name: "Acme", slug: "acme", capabilities }] } } }))
  await page.route("**/context", (route) => route.fulfill({ json: { data: { uuid: org, name: "Acme", slug: "acme", capabilities } } }))
  await page.route("**/entity-types", (route) => route.fulfill({ json: { data: [{ uuid: "type-site", key: "site", name: "Site", top_level: true, parent_type_keys: [], accepts_devices: true, carries_timezone: true, carries_location: true, member_type_keys: [], naming: null, preset_keys: [], entities_count: 1 }] } }))
  await page.route(/\/entities(\/search)?(\?|$)/, (route) => route.fulfill({ json: { data: [plant], meta: { current_page: 1, last_page: 1, per_page: 100, total: 1 } } }))
  const asked: unknown[] = []
  await page.route("**/device-placements**", (route) => {
    const body = route.request().postDataJSON()
    if (!route.request().url().endsWith("/review")) asked.push(body)
    const out = body.entity_uuid === null
    return route.fulfill({ json: { data: {
      entity: out ? null : { uuid: plant.uuid, name: plant.name, path: plant.path }, placed: out ? 0 : 1, moved: out ? 0 : 1, removed: out ? 1 : 0, unchanged: 0,
      devices_changing_site: 0, devices_changing_timezone: 0, timezone: "Europe/Berlin", renamed: [], applications: [], refused: [],
    } } })
  })
  await page.goto(`${base}/devices`)
  const table = page.getByRole("table")
  await table.getByRole("checkbox", { name: "Select Sensor 1" }).click()
  await table.getByRole("checkbox", { name: "Select Sensor 3" }).click()
  await page.getByRole("button", { name: "Bulk actions" }).click()
  await page.getByRole("menuitem", { name: "Place in the hierarchy…" }).click()
  const dialog = page.getByRole("dialog", { name: "Place 2 devices in the hierarchy" })
  await expect(dialog.getByRole("listitem").filter({ hasText: hall.path })).toContainText("1 device")
  await expect(dialog.getByRole("listitem").filter({ hasText: "Not placed" })).toContainText("1 device")
  await dialog.getByRole("combobox", { name: "Place at" }).click()
  await page.getByRole("option", { name: /Riverside/ }).first().click()
  await expect(dialog.getByRole("region", { name: "What changes" })).toContainText("1 device moves to RiversidePlant")
  await axe(page)
  await dialog.getByRole("button", { name: "Place 2 devices" }).click()
  await expect(dialog).toBeHidden()
  expect(asked).toEqual([{ entity_uuid: plant.uuid, device_uuids: [all[0]!.uuid, all[2]!.uuid] }])

  // Only those that have a place can be taken out.
  await table.getByRole("checkbox", { name: "Select Sensor 1" }).click()
  await table.getByRole("checkbox", { name: "Select Sensor 3" }).click()
  await page.getByRole("button", { name: "Bulk actions" }).click()
  await page.getByRole("menuitem", { name: "Take out of the hierarchy…" }).click()
  await page.getByRole("dialog", { name: "Take Sensor 3 out of the hierarchy" }).getByRole("button", { name: "Take out 1 device" }).click()
  await expect.poll(() => asked.length).toBe(2)
  expect(asked[1]).toEqual({ entity_uuid: null, device_uuids: [all[2]!.uuid] })
  expect(state.errors).toEqual([])
})
