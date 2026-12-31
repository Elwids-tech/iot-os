import { test, expect, type Page } from "@playwright/test"
import AxeBuilder from "@axe-core/playwright"
import { mockAssistant, openAssistant } from "./assistant-mock"
import { mockMapTiles } from "./support/map-tiles"
import type {
  Dashboard,
  DashboardSource,
  DashboardWidget,
} from "@iot-os/api-client"

/** The first time series chart, found by its accessible name. */
const timeChart = (page: Page) => page.getByRole("img", { name: / over time$/ }).first()
/** A drawn data line inside the first time series chart (axis lines are thinner). */
// Dashboard widgets draw their series 2 px wide (alert limits are 1.75).
const plotted = (page: Page) => timeChart(page).locator('svg path[stroke-width="2"]').first()

const org = "08b842d4-dbe9-44b7-a82f-8409bf31401a"
const basePath = `/organizations/${org}/dashboards`
const deviceId = "11111111-1111-4111-8111-111111111111"
const parameterId = "22222222-2222-4222-8222-222222222222"
const secondParameter = "33333333-3333-4333-8333-333333333333"
const stateParameter = "44444444-4444-4444-8444-444444444444"
const colourParameter = "55555555-5555-4555-8555-555555555555"
const energyParameter = "66666666-6666-4666-8666-666666666666"
const source: DashboardSource = {
  device_uuid: deviceId,
  parameter_uuid: parameterId,
  device_name: "Boiler room",
  label: "Temperature",
  unit: "C",
  data_type: "number",
  precision: 1,
  color: "#2563eb",
  base: { label: "Normal", color: "#64748b" },
  thresholds: [10, 30, 80].map((value) => ({
    value,
    label: `Band ${value}`,
    color: "#2563eb",
  })),
}
const panel = (
  id: string,
  type: DashboardWidget["type"],
  title: string,
): DashboardWidget => ({
  id,
  type,
  title,
  description: "",
  schema_version: 2,
  config: { sources: [structuredClone(source)] },
})

// Library and per-user fields the list and show endpoints return.
const libraryFields = {
  tags: [] as string[],
  folder: null as string | null,
  starred: false,
  last_viewed_at: null as string | null,
  created_by: 1,
  created_by_name: "Dashboard operator",
  updated_by_name: null,
}

/** Opens the title row's **Time range** popover, which holds every time control. */
async function timeRange(page: Page) {
  const dialog = page.getByRole("dialog", { name: "Time range" })
  // The trigger says whether it is open; a popover that is fading out still counts as visible.
  const trigger = page.getByRole("button", { name: /^Time range/ })
  if ((await trigger.getAttribute("aria-expanded")) !== "true") await trigger.click()
  await expect(dialog).toBeVisible()
  return dialog
}

async function setup(
  page: Page,
  manage = true,
  options: { historyDelayMs?: number } = {},
) {
  const dashboards: Dashboard[] = [
    {
      uuid: "first",
      name: "Plant overview",
      widgets: [
        panel("status", "status", "Current temperature"),
        panel("chart", "timeseries", "Temperature history"),
      ],
      layouts: {
        lg: [
          { i: "status", x: 0, y: 0, w: 6, h: 12 },
          { i: "chart", x: 6, y: 0, w: 6, h: 12 },
        ],
      },
      defaults: {
        range: { mode: "relative", preset: "6h" },
        timezone: "utc",
        refresh: 0,
      },
      revision: 1,
      ...libraryFields,
      created_at: "2026-09-01T00:00:00Z",
      updated_at: "2026-09-01T00:00:00Z",
    },
    {
      uuid: "second",
      name: "Utilities",
      widgets: [],
      layouts: {},
      defaults: {
        range: { mode: "relative", preset: "24h" },
        timezone: "browser",
        refresh: 0,
      },
      revision: 1,
      ...libraryFields,
      created_at: "2026-09-01T00:00:00Z",
      updated_at: "2026-09-01T00:00:00Z",
    },
  ]
  const calls = {
    writes: 0,
    latest: 0,
    history: 0,
    conflict: false,
    historyWindows: [] as string[],
    increase: [] as URLSearchParams[],
  }
  const errors: string[] = []
  page.on("pageerror", (error) => errors.push(error.message))
  page.on("console", (message) => {
    if (
      message.type() === "error" &&
      !message.text().includes("Failed to load resource")
    )
      errors.push(message.text())
  })
  await mockMapTiles(page)
  await page.route("**/api/**", async (route) => {
    const url = new URL(route.request().url()),
      method = route.request().method(),
      path = url.pathname
    const json = (data: unknown, status = 200) =>
      route.fulfill({ status, json: data })
    if (path === "/api/v1/me")
      return json({
        data: {
          id: 1,
          name: "Dashboard operator",
          email: "operator@example.test",
          email_verified_at: "2026-01-01",
          is_super_admin: false,
          capabilities: { platform_administration: false },
          organizations: [
            {
              uuid: org,
              name: "Acme Manufacturing",
              slug: "acme",
              capabilities: { devices: { manage, view: true } },
            },
          ],
        },
      })
    if (path.endsWith("/dashboards")) {
      if (method === "POST") {
        calls.writes++
        const created = {
          ...libraryFields,
          ...route.request().postDataJSON(),
          uuid: `created-${dashboards.length}`,
          revision: 1,
          created_at: new Date().toISOString(),
          updated_at: new Date().toISOString(),
        }
        dashboards.push(created)
        return json({ data: created })
      }
      return json({ data: dashboards })
    }
    if (path.includes("/dashboards/")) {
      const id = path.split("/").at(-1),
        index = dashboards.findIndex((d) => d.uuid === id)
      if (index < 0) return json({ message: "Not found" }, 404)
      if (method === "PUT") {
        calls.writes++
        if (calls.conflict) return json({ message: "Concurrent change" }, 409)
        dashboards[index] = {
          ...dashboards[index],
          ...route.request().postDataJSON(),
          revision: dashboards[index].revision + 1,
        }
      }
      return json({ data: dashboards[index] })
    }
    if (path.endsWith("/measurements/latest")) {
      calls.latest++
      return json({
        data: [
          {
            parameter_uuid: parameterId,
            key: "temperature",
            label: "Temperature",
            data_type: "number",
            unit: "C",
            value: 23.5,
            quality: "invalid",
            received_at: "2026-09-09T12:05:00Z",
            observed_at: "2026-09-09T11:00:00Z",
            last_valid_received_at: "2026-09-09T12:00:00Z",
            diagnostic: "Retained valid value",
            historical: false,
          },
        ],
        presence: "online",
      })
    }
    if (path.endsWith("/measurements/history")) {
      calls.history++
      calls.historyWindows.push(url.search)
      if (calls.history > 1 && options.historyDelayMs)
        await new Promise((resolve) =>
          setTimeout(resolve, options.historyDelayMs),
        )
      const start = Date.parse(url.searchParams.get("from")!),
        end = Date.parse(url.searchParams.get("to")!)
      return json({
        data: [
          {
            configuration_uuid: "configuration-1",
            unit: "C",
            data_type: "number",
            points: [0, 1, 2, 3, 4].map((i) => ({
              at: new Date(start + ((end - start) * i) / 4).toISOString(),
              value: i === 2 ? null : 20 + i,
              count: i === 2 ? 0 : 5,
            })),
          },
        ],
      })
    }
      if (path.endsWith("/measurements/increase")) {
      calls.increase.push(url.searchParams)
      // Three days of usage from the start of the requested range; the last is still counting.
      // Each sits at noon, so a daylight saving change inside the range keeps it on its day.
      const from = Date.parse(url.searchParams.get("from")!)
      return json({
        data: {
          from: url.searchParams.get("from"),
          to: url.searchParams.get("to"),
          bucket: url.searchParams.get("bucket"),
          timezone: url.searchParams.get("timezone") ?? "America/Toronto",
          unit: "kWh",
          points: [12.5, 9, 4.25].map((increase, day) => ({
            at: new Date(from + day * 86400000 + 43200000).toISOString(),
            increase,
            samples: 96,
            resets: day === 1 ? 1 : 0,
            partial: day === 2,
          })),
        },
      })
    }
      if (path.endsWith("/measurements/state-history")) {
      const parameter = url.searchParams.get("parameter_uuid")
      const from = url.searchParams.get("from")!
      const to = url.searchParams.get("to")!
      const colour = parameter === colourParameter
      return json({
        data: {
          from,
          to,
          durations: colour
            ? []
            : [
                {
                  value: true,
                  known: true,
                  data_type: "boolean",
                  duration_ms: Date.parse(to) - Date.parse(from),
                  percentage: 100,
                },
              ],
          timeline: [
            {
              from,
              to,
              value: colour ? "#22C55E" : true,
              known: true,
              data_type: colour ? "string" : "boolean",
              configuration_uuid: "configuration-1",
            },
          ],
          sampled: false,
        },
        })
      }
      if (path.endsWith("/commands")) return json({ data: [] })
      if (path.endsWith("/devices"))
      return json({
        data:
          url.searchParams.get("page") === "2"
            ? [{ uuid: deviceId, name: "Boiler room" }]
            : [{ uuid: "other", name: "Other device" }],
        meta: {
          current_page: Number(url.searchParams.get("page") ?? 1),
          last_page: 2,
          total: 2,
        },
      })
    if (path.includes("/devices/"))
      return json({
        data: {
          uuid: deviceId,
          name: "Boiler room",
          applied_configuration_uuid: "configuration-1",
          last_applied_configuration_uuid: "configuration-1",
          configurations: [
            {
              uuid: "configuration-1",
              revision: 1,
              definition: {
                profile_canonical_json: JSON.stringify({
                  parameters: [
                    {
                      uuid: parameterId,
                      key: "temperature",
                      label: "Temperature",
                      data_type: "number",
                      unit: "C",
                    },
                    {
                      uuid: secondParameter,
                      key: "return_temp",
                      label: "Return temperature",
                      data_type: "number",
                      unit: "C",
                    },
                    {
                      uuid: energyParameter,
                      key: "energy",
                      label: "Energy",
                      data_type: "number",
                      unit: "kWh",
                      kind: "counter",
                    },
                  {
                    uuid: stateParameter,
                    key: "power",
                    label: "Power",
                    data_type: "boolean",
                    unit: null,
                    kind: "state",
                    accepts_command: true,
                    reports_state: true,
                  },
                    {
                      uuid: colourParameter,
                      key: "colour",
                      label: "Colour",
                    data_type: "string",
                    unit: null,
                    format: "hex_color",
                    display: { widget: "color" },
                    kind: "state",
                    accepts_command: true,
                    reports_state: true,
                    },
                  ],
                }),
                mappings: [stateParameter, colourParameter].map(
                  (parameterUuid) => ({
                    parameter_uuid: parameterUuid,
                    metric: parameterUuid,
                    command_metric: parameterUuid,
                  }),
                ),
              },
            },
          ],
          retention: { days: 90, source: "platform" },
          reporting_timezone: "America/Toronto",
        },
      })
    return json({ data: [] })
  })
  return { dashboards, calls, errors }
}

async function menu(page: Page, title = "Current temperature") {
  await page
    .getByRole("button", { name: `Panel menu: ${title}`, exact: true })
    .click()
}

const addDialog = (page: Page) => page.getByRole("dialog", { name: "Add panel" })

/** Picks a panel that uses no device parameters from the Add panel dialog. */
async function addOther(page: Page, label: string) {
  await addDialog(page).getByRole("button", { name: label, exact: true }).click()
}

/** Ticks Boiler room parameters in the Add panel dialog. */
async function chooseParameters(page: Page, labels: RegExp[]) {
  const dialog = addDialog(page)
  const device = dialog.getByRole("button", { name: "Boiler room", exact: true })
  await expect(dialog.getByRole("button", { name: "Other device", exact: true })).toBeVisible()
  // The fixture lists Boiler room on the second page.
  if (!(await device.isVisible()))
    await dialog.getByRole("button", { name: "Show more devices", exact: true }).click()
  await device.click()
  for (const label of labels) await dialog.getByRole("checkbox", { name: label }).click()
  return dialog
}

test("the assistant sees the open dashboard, its period and that it has unsaved changes", async ({ page }) => {
  const { dashboards } = await setup(page)
  await mockAssistant(page, { readings: { enabled: true, may_change: false } })
  await page.goto(`${basePath}/${dashboards[0].uuid}`)
  const panel = await openAssistant(page)
  await expect(panel.getByRole("button", { name: /^Sees Plant overview · Last / })).toBeVisible()
  await expect(panel.getByRole("button", { name: /^Sees/ })).not.toContainText("unsaved changes")
  await page.getByRole("button", { name: "Edit dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Dashboard settings", exact: true }).click()
  await page.getByLabel("Dashboard name", { exact: true }).fill("Local draft")
  await page.getByRole("button", { name: "Close", exact: true }).click()
  await expect(panel.getByRole("button", { name: /^Sees/ })).toContainText("unsaved changes")
})

test("GPS panels use the full-page editor and long canvas drafts survive kiosk mode", async ({ page }) => {
  const { dashboards, calls, errors } = await setup(page)
  // A long canvas: panels stick to the top, so height comes from a tall panel, not a gap.
  dashboards[0].layouts.lg![1].h = 60
  await page.route("**/location-bindings", route => route.fulfill({ json: { data: [{ device_uuid: deviceId, device_name: "Field tracker" }] } }))
  await page.route("**/geofences?**", route => route.fulfill({ json: { data: [{ uuid: parameterId, name: "Pasture" }] } }))
  await page.route("**/location-map/query", route => route.fulfill({ json: { data: { devices: [], geofence: null, trail_window: "24h" } } }))
  await page.goto(basePath + "/first")
  await page.getByRole("button", { name: "Edit dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Add panel below", exact: true }).click()
  await addOther(page, "GPS map")
  await expect(page.getByRole("heading", { name: "Edit GPS map panel", exact: true })).toBeVisible()
  await page.getByRole("combobox", { name: "GPS devices", exact: true }).click()
  await page.getByRole("option", { name: "Field tracker", exact: true }).click()
  await page.keyboard.press("Escape")
  await page.getByRole("combobox", { name: "Geofence overlay", exact: true }).click()
  await page.getByRole("option", { name: "Pasture", exact: true }).click()
  await page.getByRole("button", { name: "Apply to dashboard", exact: true }).click()
  await expect(page.getByRole("button", { name: "Panel menu: GPS map", exact: true })).toBeInViewport()
  expect(calls.writes).toBe(0)
  await page.getByRole("button", { name: "Kiosk", exact: true }).click()
  await expect(page.locator("[data-kiosk]")).toBeFocused()
  await expect(page.locator("#root")).toHaveAttribute("inert", "")
  expect(await page.locator("[data-kiosk]").evaluate(el => el.scrollHeight > el.clientHeight)).toBe(true)
  await page.keyboard.press("Escape")
  await expect(page.getByText("Unsaved changes", { exact: true })).toBeVisible()
  await expect(page.locator("[data-slot=page-header]")).toHaveCSS("position", "sticky")
  await page.getByRole("button", { name: "Save dashboard", exact: true }).click()
  await expect.poll(() => calls.writes).toBe(1)
  const added = dashboards[0].widgets.at(-1)!
  expect(added.config.location_device_uuids).toEqual([deviceId])
  expect(added.config.geofence_uuid).toBe(parameterId)
  expect(dashboards[0].layouts.lg?.find(item => item.i === added.id)?.y).toBeGreaterThanOrEqual(30)
  await page.reload()
  await page.getByRole("button", { name: "Panel menu: GPS map", exact: true }).scrollIntoViewIfNeeded()
  await expect(page.getByRole("button", { name: "Panel menu: GPS map", exact: true })).toBeInViewport()
  expect(errors).toEqual([])
})

test("the GPS map editor sets up a location for a tracker that has none", async ({ page }) => {
  const { dashboards, calls, errors } = await setup(page)
  const trackerId = "77777777-7777-4777-8777-777777777777"
  const parameters = [
    { uuid: "30000000-0000-4000-8000-000000000001", key: "location.latitude", label: "Latitude", data_type: "number", unit: "deg" },
    { uuid: "30000000-0000-4000-8000-000000000002", key: "location.longitude", label: "Longitude", data_type: "number", unit: "deg" },
  ]
  let bindings: Record<string, unknown>[] = []
  const saved: Record<string, unknown>[] = []
  await page.route("**/location-bindings", route => route.fulfill({ json: { data: bindings } }))
  await page.route("**/location-bindings/*", route => {
    const input = route.request().postDataJSON()
    saved.push(input)
    bindings = [{ ...input, uuid: "binding-1", revision: 1, device_uuid: trackerId, device_name: "Field tracker" }]
    return route.fulfill({ json: { data: bindings[0] } })
  })
  await page.route("**/devices?**", route => route.fulfill({ json: {
    data: [
      { uuid: trackerId, name: "Field tracker", lifecycle: "active", profile: { uuid: "gps-profile", name: "GPS tracker", revision: 1 } },
      { uuid: deviceId, name: "Boiler room", lifecycle: "active", profile: { uuid: "boiler-profile", name: "Boiler", revision: 1 } },
    ],
    meta: { current_page: 1, last_page: 1, total: 2 },
  } }))
  await page.route("**/device-profiles/*", route => route.fulfill({ json: { data: route.request().url().endsWith("/gps-profile")
    ? { uuid: "gps-profile", parameters }
    : { uuid: "boiler-profile", parameters: [{ uuid: parameterId, key: "temperature", data_type: "number", unit: "C" }] } } }))
  await page.route(`**/devices/${trackerId}`, route => route.fulfill({ json: { data: {
    uuid: trackerId,
    name: "Field tracker",
    applied_configuration_uuid: "gps-configuration",
    last_applied_configuration_uuid: "gps-configuration",
    configurations: [{ uuid: "gps-configuration", definition: { profile_canonical_json: JSON.stringify({ parameters }), mappings: [] } }],
  } } }))
  await page.route("**/geofences?**", route => route.fulfill({ json: { data: [] } }))
  await page.route("**/location-map/query", route => route.fulfill({ json: { data: { devices: [], geofence: null, trail_window: "24h" } } }))
  await page.goto(basePath + "/first")
  await page.getByRole("button", { name: "Edit dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Add panel below", exact: true }).click()
  await addOther(page, "GPS map")
  await expect(page.getByText("This device reports coordinates but has no saved location.")).toBeVisible()
  await expect(page.getByRole("listitem").filter({ hasText: "Boiler room" })).toHaveCount(0)
  await page.getByRole("listitem").filter({ hasText: "Field tracker" }).getByRole("button", { name: "Set up location" }).click()
  const sheet = page.getByRole("dialog", { name: "Set up location" })
  await expect(sheet.getByRole("combobox", { name: "Longitude" })).toHaveText("Longitude · location.longitude (deg)")
  await expect(sheet.getByText("Suggested values, not saved yet")).toBeVisible()
  // The sheet fades in; axe samples colours mid-fade unless it waits (docs/dev/gotchas.md).
  await page.waitForFunction(() => document.getAnimations().length === 0)
  expect((await new AxeBuilder({ page }).include("[role=dialog]").analyze()).violations).toEqual([])
  await sheet.getByRole("button", { name: "Save location" }).click()
  await expect(sheet).toHaveCount(0)
  expect(saved).toEqual([expect.objectContaining({ revision: 0, configuration_uuid: "gps-configuration", accuracy_parameter_uuid: null })])
  await expect(page.getByText("This device reports coordinates but has no saved location.")).toHaveCount(0)
  await expect(page.getByRole("combobox", { name: "GPS devices", exact: true })).toHaveText("1 selected")
  // The dashboard's own draft survives the sheet: applying still adds the panel with the tracker.
  await page.getByRole("button", { name: "Apply to dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Save dashboard", exact: true }).click()
  await expect.poll(() => calls.writes).toBe(1)
  expect(dashboards[0].widgets.at(-1)!.config.location_device_uuids).toEqual([trackerId])
  expect(errors).toEqual([])
})

test("a search in the map panel does not break the geofence list", async ({ page }) => {
  await setup(page)
  await page.route("**/location-bindings", route => route.fulfill({ json: { data: [] } }))
  await page.route("**/geofences?**", route => route.fulfill({ json: { data: [], meta: { current_page: 1, last_page: 1, total: 0 } } }))
  await page.goto(basePath + "/first")
  await page.getByRole("button", { name: "Edit dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Add panel below", exact: true }).click()
  await addOther(page, "GPS map")
  await page.getByRole("combobox", { name: "Geofence overlay", exact: true }).click()
  // A word the list could also file itself under, read by the panel before the list opens.
  const read = page.waitForResponse(/geofences\?.*search=all/)
  await page.getByRole("combobox", { name: "Search geofence overlay" }).fill("all")
  await read
  await page.keyboard.press("Escape")
  // Within the app, so what the panel read is still held.
  await page.getByRole("link", { name: "Hierarchy" }).first().click()
  await page.getByRole("link", { name: "Geofences" }).first().click()
  await expect(page.getByText("No geofences yet")).toBeVisible()
})

test("multiple dashboards, explicit apply/save, and save before switching", async ({
  page,
}, info) => {
  const { dashboards, calls, errors } = await setup(page)
  await page.goto(basePath)
  await expect(page.getByText("Plant overview", { exact: true })).toBeVisible()
  await expect(page.getByText("Utilities", { exact: true })).toBeVisible()
  await page.getByRole("button", { name: "New dashboard", exact: true }).click()
  await page.getByLabel("Dashboard name", { exact: true }).fill("Cooling plant")
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Create dashboard", exact: true })
    .click()
  await expect(page).toHaveURL(/dashboards\/created-2$/)
  expect(dashboards).toHaveLength(3)
  await page.goto(basePath + "/first")
  await expect(page.getByText("23.5", { exact: false }).first()).toBeVisible()
  const before = calls.writes
  await page
    .getByRole("button", { name: "Edit dashboard", exact: true })
    .click()
  await menu(page)
  await page.getByRole("menuitem", { name: "Edit panel", exact: true }).click()
  await page.getByLabel("Panel title", { exact: true }).fill("Cooling status")
  await page.getByRole("button", { name: "Add threshold", exact: true }).click()
  await page.getByRole("spinbutton", { name: "Threshold 4: from" }).fill("50")
  await page
    .getByRole("button", { name: "Apply to dashboard", exact: true })
    .click()
  expect(calls.writes).toBe(before)
  await page.getByRole("button", { name: "Plant overview", exact: true }).click()
  await page.getByRole("option", { name: "Utilities", exact: true }).click()
  await expect(page.getByRole("alertdialog")).toBeVisible()
  await page
    .getByRole("button", { name: "Save and leave", exact: true })
    .click()
  await expect(page).toHaveURL(/dashboards\/second$/)
  expect(calls.writes).toBe(before + 1)
  expect(dashboards[0].widgets[0].title).toBe("Cooling status")
  expect(dashboards[0].widgets[0].config.sources[0].thresholds).toHaveLength(4)
  expect(dashboards[1].widgets).toHaveLength(0)
  await page.goto(basePath + "/first")
  await expect(page.getByText("Cooling status", { exact: true })).toBeVisible()
  await expect(plotted(page)).toBeVisible()
  await page.screenshot({ path: info.outputPath("dashboard-desktop.png") })
  expect(errors).toEqual([])
})

test("time travel changes chart queries, never latest values or saved defaults", async ({
  page,
}, info) => {
  const { dashboards, calls, errors } = await setup(page)
  await page.goto(basePath + "/first")
  await expect(plotted(page)).toBeVisible()
  await expect(page.getByText("Latest", { exact: true })).toHaveCount(0)
  await expect(page.getByText("Time range", { exact: true })).toHaveCount(0)
  // Why a reading is stale sits behind the footer's warning icon.
  await expect(page.getByRole("button", { name: /Showing the last valid value/ })).toBeVisible()
  const defaults = structuredClone(dashboards[0].defaults),
    latest = calls.latest
  await timeRange(page)
  await page.getByLabel("From", { exact: true }).fill("2026-09-01T00:00")
  await page.getByLabel("To", { exact: true }).fill("2026-09-02T00:00")
  await page
    .getByRole("button", { name: "Apply time range", exact: true })
    .click()
  await expect(page).toHaveURL(/from=2026-09-01/)
  await expect
    .poll(() => calls.historyWindows.some((w) => w.includes("2026-09-01")))
    .toBe(true)
  expect(calls.latest).toBe(latest)
  expect(calls.writes).toBe(0)
  expect(dashboards[0].defaults).toEqual(defaults)
  await expect(
    page
      .locator('[data-slot="widget-footer"]')
      .filter({ has: page.getByRole("button", { name: /Showing the last valid value/ }) })
      .locator("time"),
  ).toHaveAttribute("title", /12:00/)
  await page.goBack()
  await expect(page.getByRole("button", { name: "Time range: Last 6 hours" })).toBeVisible()
  await expect(
    (await timeRange(page)).getByRole("radio", { name: "Last 6 hours", exact: true }),
  ).toHaveAttribute("aria-checked", "true")
  await page.keyboard.press("Escape")
  await page.setViewportSize({ width: 390, height: 844 })
  await expect
    .poll(() =>
      page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth + 1,
      ),
    )
    .toBe(true)
  await page.screenshot({
    path: info.outputPath("dashboard-mobile.png"),
    fullPage: true,
  })
  expect(errors).toEqual([])
})

test("cancel and conflict preserve saved data and unsaved drafts", async ({
  page,
}) => {
  const { dashboards, calls, errors } = await setup(page)
  await page.goto(basePath + "/first")
  await page
    .getByRole("button", { name: "Edit dashboard", exact: true })
    .click()
  await page
    .getByRole("button", { name: "Dashboard settings", exact: true })
    .click()
  await page.getByLabel("Dashboard name", { exact: true }).fill("Local draft")
  await page.getByRole("button", { name: "Close", exact: true }).click()
  await page
    .getByRole("button", { name: "Cancel editing", exact: true })
    .click()
  await page
    .getByRole("button", { name: "Discard and reload", exact: true })
    .click()
  expect(calls.writes).toBe(0)
  await expect(
    page.getByRole("heading", { name: "Plant overview", exact: true }),
  ).toBeVisible()
  await page
    .getByRole("button", { name: "Edit dashboard", exact: true })
    .click()
  await page
    .getByRole("button", { name: "Dashboard settings", exact: true })
    .click()
  await page
    .getByLabel("Dashboard name", { exact: true })
    .fill("Preserved draft")
  await page.getByRole("button", { name: "Close", exact: true }).click()
  calls.conflict = true
  await page
    .getByRole("button", { name: "Save dashboard", exact: true })
    .click()
  await expect(
    page.getByRole("button", { name: "Reload saved dashboard…", exact: true }),
  ).toBeVisible()
  await page
    .getByRole("button", { name: "Dashboard settings", exact: true })
    .click()
  await expect(page.getByLabel("Dashboard name", { exact: true })).toHaveValue(
    "Preserved draft",
  )
  expect(dashboards[0].name).toBe("Plant overview")
  expect(errors).toEqual([])
})

test("paginated selectors, no-reading parameters, per-source copying, and panel preview", async ({
  page,
}, info) => {
  const { calls, errors } = await setup(page)
  await page.goto(basePath + "/first")
  await page
    .getByRole("button", { name: "Edit dashboard", exact: true })
    .click()
  await menu(page)
  await page.getByRole("menuitem", { name: "Edit panel", exact: true }).click()
  await page.getByRole("combobox", { name: "Device", exact: true }).click()
  await page
    .getByRole("button", { name: "Next device options", exact: true })
    .click()
  await page.getByRole("option", { name: "Boiler room", exact: true }).click()
  await page.getByRole("combobox", { name: "Parameter", exact: true }).click()
  await page.getByRole("option", { name: /Return temperature/ }).click()
  await page.getByRole("button", { name: "Add parameter", exact: true }).click()
  await expect(
    page.getByText("Waiting for a reading", { exact: true }),
  ).toBeVisible()
  await page
    .getByRole("combobox", { name: "Configure parameter", exact: true })
    .click()
  await page
    .getByRole("option", { name: "Temperature · Boiler room", exact: true })
    .click()
  await page
    .getByRole("button", { name: "Copy thresholds", exact: true })
    .click()
  await page.getByRole("checkbox", { name: /Return temperature/ }).check()
  await page
    .getByRole("button", { name: "Replace selected thresholds", exact: true })
    .click()
  await page.screenshot({ path: info.outputPath("panel-editor.png") })
  const audit = await new AxeBuilder({ page })
    .withTags(["wcag2a", "wcag2aa"])
    .analyze()
  expect(
    audit.violations.map((v) => ({
      id: v.id,
      nodes: v.nodes.map((n) => n.target),
    })),
  ).toEqual([])
  await page
    .getByRole("button", { name: "Apply to dashboard", exact: true })
    .click()
  expect(calls.writes).toBe(0)
  expect(errors).toEqual([])
})

test("a picker opened right after another closes stays open on a busy page", async ({
  page,
}) => {
  const { errors } = await setup(page)
  // A busy page runs the closed picker's focus return late, after the next
  // picker has opened. Holding zero-delay timers back makes that certain, and
  // without animations the closed picker is gone before the next one opens.
  await page.addInitScript(() => {
    const later = window.setTimeout
    window.setTimeout = ((handler: TimerHandler, delay?: number, ...rest: unknown[]) =>
      later(handler, delay || 500, ...rest)) as typeof window.setTimeout
  })
  await page.goto(basePath + "/first")
  await page.addStyleTag({ content: "* { animation: none !important; }" })
  await page
    .getByRole("button", { name: "Edit dashboard", exact: true })
    .click()
  await menu(page)
  await page.getByRole("menuitem", { name: "Edit panel", exact: true }).click()
  await page.getByRole("combobox", { name: "Device", exact: true }).click()
  await page
    .getByRole("button", { name: "Next device options", exact: true })
    .click()
  await page.getByRole("option", { name: "Boiler room", exact: true }).click()
  await page.getByRole("combobox", { name: "Parameter", exact: true }).click()
  await page.waitForTimeout(1000)
  await expect(page.getByRole("dialog", { name: "Parameter", exact: true })).toBeVisible()
  await expect(page.getByRole("combobox", { name: "Search parameter", exact: true })).toBeFocused()
  await page.getByRole("option", { name: /Return temperature/ }).click()
  await expect(page.getByRole("combobox", { name: "Parameter", exact: true })).toHaveText(/Return temperature/)
  expect(errors).toEqual([])
})

test("a picker keeps its options while the same list is read again", async ({ page }) => {
  const { dashboards, errors } = await setup(page)
  Object.assign(dashboards[0], { access: "organization", abilities: { edit: true, share: true, delete: true } })
  await page.clock.install()
  let reads = 0
  let answer = () => {}
  await page.route("**/dashboard-share-targets**", async (route) => {
    if (++reads > 1) await new Promise<void>((resolve) => (answer = resolve))
    return route.fulfill({ json: { data: { roles: [{ type: "role", id: 7, name: "Shift supervisors", detail: "6 members" }], users: [] } } })
  })
  await page.route("**/dashboards/first/access", (route) =>
    route.fulfill({ json: { data: { owner: { id: 1, name: "Dashboard operator" }, access: "organization", shares: [] } } }),
  )
  await page.goto(basePath + "/first")
  await page.getByRole("button", { name: "Share", exact: true }).click()
  const dialog = page.getByRole("dialog", { name: "Share Plant overview" })
  await dialog.getByRole("combobox", { name: "Add people or roles", exact: true }).click()
  const option = page.getByRole("option", { name: "Shift supervisors · 6 members", exact: true })
  await expect(option).toBeVisible()
  // The connection drops and comes back once the list is old enough to read again.
  await page.clock.fastForward(40_000)
  await page.evaluate(() => {
    window.dispatchEvent(new Event("offline"))
    window.dispatchEvent(new Event("online"))
  })
  await expect.poll(() => reads).toBe(2)
  await expect(page.locator("[cmdk-list]")).toHaveAttribute("aria-busy", "true")
  await expect(option).toBeVisible()
  await option.click()
  await expect(dialog.getByRole("list", { name: "People and roles with access" })).toContainText("Shift supervisors")
  answer()
  expect(errors).toEqual([])
})

test("state and colour history panels select only compatible parameters", async ({
  page,
}) => {
  const { dashboards, calls, errors } = await setup(page)
  await page.goto(basePath + "/first")
  await page
    .getByRole("button", { name: "Edit dashboard", exact: true })
    .click()

  async function addHistoryPanel(
    type: "State history" | "Colour history",
    parameter: RegExp,
    other: { type: string; reason: string },
  ) {
    await page.getByRole("button", { name: "Add panel", exact: true }).click()
    const dialog = await chooseParameters(page, [parameter])
    // The other history panel cannot show this parameter and says why.
    await dialog.getByRole("combobox", { name: /^Visualization:/ }).click()
    const unavailable = page.getByRole("option", { name: new RegExp(`^${other.type}`) })
    await expect(unavailable).toHaveAttribute("aria-disabled", "true")
    await expect(unavailable).toContainText(other.reason)
    await page.keyboard.press("Escape")
    await dialog
      .getByRole("article", { name: `${type} suggestion` })
      .getByRole("button", { name: "Add panel", exact: true })
      .click()
    await expect(dialog).toHaveCount(0)
  }

  await addHistoryPanel("State history", /^Power/, { type: "Colour history", reason: "Needs colour parameters." })
  await expect(page.getByText("On (1)", { exact: true })).toBeVisible()
  await addHistoryPanel("Colour history", /^Colour/, { type: "State history", reason: "Needs boolean or enum parameters." })
  await expect(page.getByText("#22C55E", { exact: true })).toBeVisible()

  await page
    .getByRole("button", { name: "Save dashboard", exact: true })
    .click()
  await expect.poll(() => calls.writes).toBe(1)
  expect(dashboards[0].widgets.map((widget) => widget.type)).toEqual(
    expect.arrayContaining(["state_history", "color_history"]),
  )
  expect(errors).toEqual([])
})

test("consumption panels show counter usage per day in the site's time zone", async ({
  page,
}, info) => {
  const { dashboards, calls, errors } = await setup(page)
  await page.goto(basePath + "/first")
  await page.getByRole("button", { name: "Edit dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Add panel", exact: true }).click()
  const dialog = await chooseParameters(page, [/^Energy/])
  // A running total leads with consumption, previewed with its data.
  const suggestion = dialog.getByRole("article", { name: "Consumption suggestion" })
  await expect(suggestion).toContainText("Best fit")
  await expect(suggestion).toContainText("meter resets handled")
  await expect(dialog.getByRole("article", { name: "Gauge suggestion" })).toHaveCount(0)
  await suggestion.getByRole("button", { name: "Customize", exact: true }).click()

  await page.getByRole("combobox", { name: "Period", exact: true }).click()
  await page.getByRole("option", { name: "Last 7 days", exact: true }).click()
  await expect(page.getByRole("combobox", { name: "Bars", exact: true })).toHaveCount(0)
  await page.getByRole("button", { name: "Apply to dashboard", exact: true }).click()

  const panel = page.locator(".react-grid-item").filter({ has: page.getByRole("button", { name: "Panel menu: Energy", exact: true }) })
  await expect(panel.getByText("Last 7 days so far · per day")).toBeVisible()
  await expect(panel.getByText(/^25\.75\s*kWh$/)).toBeVisible()
  await expect(panel.getByRole("note")).toContainText("1 meter reset or rollover handled.")
  await expect(panel.getByRole("note")).toContainText("Days start at midnight, America/Toronto time.")
  const chart = panel.getByRole("img", { name: /^Energy: kWh per day/ })
  await expect(chart.locator("svg")).toBeVisible()
  // Three bars for the three days with readings, drawn as SVG paths.
  await expect.poll(() => chart.locator("svg path[fill]").count()).toBeGreaterThanOrEqual(3)
  // A screen-reader table carries every day; days without readings stay empty, not zero.
  const rows = panel.locator(".sr-only table tbody tr")
  await expect(rows).toHaveCount(7)
  await expect(rows.nth(2)).toContainText("4.25 kWh (partial)")
  await expect(rows.nth(6)).toContainText("No readings")
  // The calendar week is cut at Toronto midnight and asks for that zone.
  const request = calls.increase.at(-1)!
  expect(request.get("bucket")).toBe("1d")
  expect(request.get("timezone")).toBe("America/Toronto")
  const torontoClock = new Intl.DateTimeFormat("en-GB", { timeZone: "America/Toronto", hour: "2-digit", minute: "2-digit", hourCycle: "h23" })
  expect(torontoClock.format(new Date(request.get("from")!))).toBe("00:00")
  await page.screenshot({ path: info.outputPath("consumption.png") })
  const audit = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa"]).analyze()
  expect(audit.violations.map((v) => ({ id: v.id, nodes: v.nodes.map((n) => n.target) }))).toEqual([])

  await page.getByRole("button", { name: "Save dashboard", exact: true }).click()
  await expect.poll(() => calls.writes).toBe(1)
  const saved = dashboards[0].widgets.find((w) => w.type === "consumption")!
  expect(saved.config).toMatchObject({ period: "7d", bucket: "auto" })
  expect(saved.config.sources.map((s) => s.parameter_uuid)).toEqual([energyParameter])
  expect(errors).toEqual([])
})

test("a stacked consumption panel adds up a dozen meters and stays readable", async ({ page }, info) => {
  const { dashboards, calls, errors } = await setup(page)
  // Meter 12 has no readings. The others used 10, 20 … 110 kWh on the first day and 5 kWh each so far on the second.
  const meters = Array.from({ length: 12 }, (_, n) => `77777777-7777-4777-8777-${String(n + 1).padStart(12, "0")}`)
  await page.route("**/measurements/increase?**", (route) => {
    const url = new URL(route.request().url())
    const meter = meters.findIndex((uuid) => url.pathname.includes(uuid)) + 1
    const from = Date.parse(url.searchParams.get("from")!)
    return route.fulfill({ json: { data: {
      from: url.searchParams.get("from"), to: url.searchParams.get("to"), bucket: url.searchParams.get("bucket"), timezone: "America/Toronto", unit: "kWh",
      points: meter === 12 ? [] : [meter * 10, 5].map((increase, day) => ({ at: new Date(from + day * 86400000 + 43200000).toISOString(), increase, samples: 96, resets: 0, partial: day === 1 })),
    } } })
  })
  const palette = ["#3987e5", "#d95926", "#199e70", "#c98500", "#d55181", "#9085e9"]
  dashboards[0].widgets = [{
    id: "usage", schema_version: 2, type: "consumption", title: "Energy of all meters", description: "",
    config: {
      stacked: true, period: "7d", bucket: "auto",
      sources: meters.map((device_uuid, n) => ({ ...structuredClone(source), device_uuid, device_name: `Meter ${n + 1}`, parameter_uuid: energyParameter, label: "Energy", unit: "kWh", precision: 0, color: palette[n % 6], thresholds: [] })),
    },
  }]
  dashboards[0].layouts = { lg: [{ i: "usage", x: 0, y: 0, w: 8, h: 18 }] }
  await page.goto(basePath + "/first")

  const panel = page.locator(".react-grid-item")
  await expect(panel.getByText(/^715\s*kWh$/)).toBeVisible()
  await expect(panel.getByText("Last 7 days so far · 11 counters together · per day")).toBeVisible()
  await expect(panel.getByRole("note")).toContainText("1 of 12 counters has no readings here, so the total leaves it out.")
  // The largest first, by device alone, and the one without readings last.
  const legend = panel.getByRole("list", { name: "Chart legend" }).getByRole("listitem")
  await expect(legend).toHaveCount(12)
  await expect(legend.first()).toHaveText(/^Meter 11\s*Total 115 kWh$/)
  await expect(legend.last()).toHaveText(/^Meter 12\s*Total —$/)
  const days = panel.locator(".sr-only table tbody tr")
  await expect(days.first().locator("td").first()).toHaveText("660 kWh")
  await expect(days.last().locator("td").first()).toHaveText("No readings")

  // The tooltip leads with the total and keeps to the largest.
  const chart = panel.getByRole("img", { name: /^Energy of all meters: kWh per day/ })
  await expect(chart.locator("svg")).toBeVisible()
  const box = (await chart.boundingBox())!
  await page.mouse.move(box.x + box.width * 0.12, box.y + box.height * 0.6)
  await expect(chart.getByText("4 more")).toBeVisible()
  await expect(chart.getByText("660 kWh")).toBeVisible()
  await expect(chart.getByText("Meter 3", { exact: true })).toHaveCount(0)
  await page.screenshot({ path: info.outputPath("consumption-stacked.png") })
  await page.mouse.move(0, 0)
  const audit = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa"]).analyze()
  expect(audit.violations.map((v) => ({ id: v.id, nodes: v.nodes.map((n) => n.target) }))).toEqual([])

  // On a phone, the table's many columns stay hidden without making the page wider.
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(panel.getByText(/^715\s*kWh$/)).toBeVisible()
  await page.waitForFunction(() => document.querySelector(".react-grid-item")!.getBoundingClientRect().right <= 390)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390)
  await page.screenshot({ path: info.outputPath("consumption-phone.png") })
  await page.setViewportSize({ width: 1440, height: 1000 })

  // The editor's choice between the two: side by side has no total.
  await page.goto(basePath + "/first?edit-panel=usage")
  await expect(page.getByRole("radio", { name: "Stacked", exact: true })).toBeChecked()
  await page.screenshot({ path: info.outputPath("consumption-editor.png") })
  await page.getByRole("radio", { name: "Side by side", exact: true }).click()
  await expect(page.getByText(/^715\s*kWh$/)).toHaveCount(0)
  await page.getByRole("button", { name: "Apply to dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Save dashboard", exact: true }).click()
  await expect.poll(() => calls.writes).toBe(1)
  expect("stacked" in dashboards[0].widgets[0].config).toBe(false)
  expect(dashboards[0].widgets[0].config.sources).toHaveLength(12)
  expect(errors).toEqual([])
})

test("a link to the panel editor opens the dashboard to read on a phone", async ({ page }) => {
  const { errors } = await setup(page)
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto(basePath + "/first?edit-panel=chart")
  await expect(page.getByText("Temperature history").first()).toBeVisible()
  await expect(page).not.toHaveURL(/edit-panel/)
  await expect(page.getByLabel("Panel title", { exact: true })).toHaveCount(0)
  expect(errors).toEqual([])
})

test("the context panel does not say there are no alerts or commands before it has read them", async ({ page }) => {
  await setup(page)
  await page.route("**/api/**/alerts?*", (route) => route.fulfill({ status: 500, json: { message: "Alerts are unavailable." } }))
  let answer = () => {}
  const held = new Promise<void>((resolve) => { answer = resolve })
  await page.route("**/api/**/commands", async (route) => { await held; await route.fulfill({ json: { data: [] } }) })
  await page.goto(basePath + "/first")
  await page.getByRole("button", { name: "Context panel" }).click()
  const rail = page.getByRole("complementary", { name: "Dashboard context" })
  await expect(rail.getByText("Alerts are unavailable.")).toBeVisible()
  await expect(rail.getByText("Active alerts could not be read.")).toBeVisible()
  await expect(rail.getByText("No active alerts")).toHaveCount(0)
  await expect(rail.getByText("No recent commands")).toHaveCount(0)
  answer()
  await expect(rail.getByText("No recent commands")).toBeVisible()
})

test("viewers can explore dashboards but cannot create or edit", async ({
  page,
}) => {
  const { errors } = await setup(page, false)
  await page.goto(basePath)
  await expect(page.getByText("Plant overview", { exact: true })).toBeVisible()
  await expect(
    page.getByRole("button", { name: "New dashboard", exact: true }),
  ).toHaveCount(0)
  await page.goto(basePath + "/first?edit-panel=status")
  await expect(page).not.toHaveURL(/edit-panel/)
  await expect(page.getByLabel("Panel title", { exact: true })).toHaveCount(0)
  await expect(
    page.getByRole("button", { name: "Edit dashboard", exact: true }),
  ).toHaveCount(0)
  await menu(page)
  await expect(
    page.getByRole("menuitem", { name: "Edit panel", exact: true }),
  ).toHaveCount(0)
  await page
    .getByRole("menuitem", { name: "View fullscreen", exact: true })
    .click()
  await expect(page.getByRole("dialog")).toBeVisible()
  expect(errors).toEqual([])
})

test("control panels group devices and persist responsive card columns", async ({
  page,
}) => {
  const { dashboards, calls, errors } = await setup(page)
  await page.goto(basePath + "/first")
  await page
    .getByRole("button", { name: "Edit dashboard", exact: true })
    .click()
  await page.getByRole("button", { name: "Add panel", exact: true }).click()
  const dialog = await chooseParameters(page, [/^Power/, /^Colour/])
  // Writable parameters lead with controls, previewed with their data.
  const suggestion = dialog.getByRole("article", { name: "Controls suggestion" })
  await expect(suggestion).toContainText("Best fit")
  await expect(suggestion).toContainText("All writable")
  await suggestion.getByRole("button", { name: "Customize", exact: true }).click()
  await expect(page.getByRole("combobox", { name: "Visualization: Controls" })).toBeVisible()
  const columns = page.locator('[aria-label="Cards per row"]')
  await expect(columns.locator('[data-state="on"]')).toHaveText("Auto")
  await columns.getByText("3", { exact: true }).click()
  await page
    .getByRole("button", { name: "Apply to dashboard", exact: true })
    .click()

  const grid = page.locator('.device-controls-grid[data-columns="3"]')
  await expect(grid).toBeVisible()
  await expect(grid.locator(":scope > div")).toHaveCount(2)
  await expect(grid.locator("xpath=../../..").locator("h3")).toHaveCount(1)
  await page
    .getByRole("button", { name: "Save dashboard", exact: true })
    .click()

  await expect.poll(() => calls.writes).toBe(1)
  expect(
    dashboards[0].widgets.find((widget) => widget.type === "controls")?.config
      .columns,
  ).toBe(3)
  expect(errors).toEqual([])
})

test("dashboard settings use a side sheet and panels expose fit height", async ({
  page,
}) => {
  const { dashboards, calls, errors } = await setup(page)
  await page.goto(basePath + "/first")
  await page
    .getByRole("button", { name: "Edit dashboard", exact: true })
    .click()

  await expect(
    page.getByRole("heading", { name: "Dashboard settings", exact: true }),
  ).toHaveCount(0)
  await page
    .getByRole("button", { name: "Dashboard settings", exact: true })
    .click()
  const settings = page.getByRole("dialog", { name: "Dashboard settings" })
  await expect(settings).toBeVisible()
  await expect(settings.getByText("Current viewing settings")).toBeVisible()
  await settings.getByLabel("Dashboard name", { exact: true }).fill("Plant floor")
  await settings.getByRole("button", { name: "Close", exact: true }).click()

  const panel = page.locator(".react-grid-item").first()
  await expect(panel.locator(".react-resizable-handle-s")).toBeVisible()
  await expect(panel.locator(".react-resizable-handle-e")).toBeVisible()
  await expect(panel.locator(".react-resizable-handle-se")).toBeVisible()
  await menu(page)
  await page
    .getByRole("menuitem", { name: "Fit height to content", exact: true })
    .click()
  await page
    .getByRole("button", { name: "Save dashboard", exact: true })
    .click()

  await expect.poll(() => calls.writes).toBe(1)
  expect(dashboards[0].name).toBe("Plant floor")
  expect(
    Object.values(dashboards[0].layouts)
      .flat()
      .some((item) => item?.i === "status" && item.h < 12),
  ).toBe(true)
  expect(errors).toEqual([])
})

test("a Stat's look is chosen in the editor, and a default is saved as nothing", async ({ page }) => {
  const { calls, dashboards, errors } = await setup(page)
  await page.goto(basePath + "/first?edit-panel=status")
  const look = (group: string, choice: string) =>
    page.getByRole("radiogroup", { name: group, exact: true }).or(page.getByRole("group", { name: group, exact: true })).getByRole("radio", { name: choice, exact: true })
  const tile = page.locator("[data-slot=stat-tile]")
  // The fixture's readings run from 20 to 24, over the dashboard's six hours.
  await expect(tile).toContainText("Low 20")
  await expect(tile).toContainText("high 24")
  await expect(tile.locator("[data-slot=stat-trend]")).toBeVisible()
  await expect(page.getByRole("button", { name: "Reset to defaults", exact: true })).toBeDisabled()

  await look("Alignment", "Right").click()
  await expect(tile).toHaveAttribute("data-align", "right")
  await look("Unit", "By name: beside the reading's name").click()
  await expect(tile).toContainText("(C)")
  await look("Line under the value", "Change").click()
  await expect(tile).toContainText("in 6 h")
  await look("Text size", "S, small").click()
  await expect(tile.locator("[data-slot=widget-value]")).toHaveCSS("font-size", "20px")
  await page.getByLabel("Show the trend", { exact: true }).click()
  await expect(tile.locator("[data-slot=stat-trend]")).toHaveCount(0)
  await page.getByLabel("Shorten large numbers", { exact: true }).click()
  // Back to a default: no key is kept.
  await look("Unit", "Small, after the value").click()

  await page.getByRole("button", { name: "Apply to dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Save dashboard", exact: true }).click()
  await expect.poll(() => calls.writes).toBe(1)
  const config = dashboards[0].widgets[0].config
  expect(config).toMatchObject({ align: "right", detail: "change", value_size: "sm", trend: false })
  expect("unit_style" in config).toBe(false)
  expect(config.sources[0].shorten).toBe(true)

  await page.goto(basePath + "/first?edit-panel=status")
  await page.getByRole("button", { name: "Reset to defaults", exact: true }).click()
  await expect(tile).toHaveAttribute("data-align", "left")
  await expect(tile.locator("[data-slot=stat-trend]")).toBeVisible()
  expect(errors).toEqual([])
})

test("dragging and duplication stay in the draft until Save", async ({
  page,
}) => {
  const { calls, dashboards, errors } = await setup(page)
  await page.goto(basePath + "/first")
  await page
    .getByRole("button", { name: "Edit dashboard", exact: true })
    .click()
  const handle = await page
    .getByLabel("Drag panel", { exact: true })
    .first()
    .boundingBox()
  expect(handle).not.toBeNull()
  await page.mouse.move(handle!.x + 5, handle!.y + 5)
  await page.mouse.down()
  await page.mouse.move(handle!.x + 100, handle!.y + 160, { steps: 12 })
  await page.mouse.up()
  await expect(page.getByText("Unsaved changes", { exact: true })).toBeVisible()
  expect(calls.writes).toBe(0)
  await menu(page)
  await page
    .getByRole("menuitem", { name: "Duplicate panel", exact: true })
    .click()
  await expect(
    page.getByText("Current temperature (copy)", { exact: true }),
  ).toBeVisible()
  expect(calls.writes).toBe(0)
  await page
    .getByRole("button", { name: "Save dashboard", exact: true })
    .click()
  await expect.poll(() => calls.writes).toBe(1)
  expect(dashboards[0].widgets).toHaveLength(3)
  expect(Object.keys(dashboards[0].layouts)).toContain("md")
  expect(errors).toEqual([])
})

test("panels stick to the top or the panel above, so a drag down never strands one", async ({ page }) => {
  const { dashboards, calls, errors } = await setup(page)
  // Saved with a gap above the chart, as free placement allowed.
  dashboards[0].layouts.lg![1].y = 48
  await page.setViewportSize({ width: 1440, height: 1000 })
  await page.goto(basePath + "/first")
  const status = page.locator("#panel-status")
  const chart = page.locator("#panel-chart")
  const top = async (panel: typeof chart) => Math.round((await panel.boundingBox())!.y)
  await expect(chart).toBeVisible()
  await expect.poll(() => top(chart)).toBe(await top(status))

  await page.getByRole("button", { name: "Edit dashboard", exact: true }).click()
  const handle = (await chart.getByLabel("Drag panel", { exact: true }).boundingBox())!
  await page.mouse.move(handle.x + 5, handle.y + 5)
  await page.mouse.down()
  await page.mouse.move(handle.x + 5, handle.y + 420, { steps: 14 })
  await page.mouse.up()
  // Nothing sits above it, so it returns to the top instead of staying where it was dropped.
  await expect.poll(() => top(chart)).toBe(await top(status))
  // Saving any change stores the layout as drawn, without the old gap.
  await menu(page)
  await page.getByRole("menuitem", { name: "Duplicate panel", exact: true }).click()
  await page.getByRole("button", { name: "Save dashboard", exact: true }).click()
  await expect.poll(() => calls.writes).toBe(1)
  expect(dashboards[0].layouts.lg?.find((item) => item.i === "chart")?.y).toBe(0)
  expect(errors).toEqual([])
})

test("owners restrict a dashboard and share it with a role and a member", async ({ page }) => {
  const { dashboards, errors } = await setup(page)
  Object.assign(dashboards[0], { access: "organization", abilities: { edit: true, share: true, delete: true } })
  const access = {
    access: "organization",
    owner: { id: 1, name: "Dashboard operator" },
    shares: [] as Record<string, unknown>[],
  }
  const names: Record<string, { name: string; detail: string }> = {
    "role:7": { name: "Shift supervisors", detail: "6 members" },
    "user:12": { name: "Pat Lee", detail: "pat@example.test" },
  }
  let saved: Record<string, unknown> | null = null
  await page.route("**/dashboard-share-targets**", (route) =>
    route.fulfill({
      json: {
        data: {
          roles: [{ type: "role", id: 7, ...names["role:7"] }],
          users: [{ type: "user", id: 12, ...names["user:12"] }],
        },
      },
    }),
  )
  await page.route("**/dashboards/first/access", (route) => {
    if (route.request().method() === "PUT") {
      saved = route.request().postDataJSON()
      const body = saved as { access: string; shares: { type: string; id: number; level: string }[] }
      access.access = body.access
      access.shares = body.shares.map((share) => ({ ...share, ...names[`${share.type}:${share.id}`] }))
      dashboards[0].access = body.access as "organization" | "restricted"
    }
    return route.fulfill({ json: { data: access } })
  })
  await page.goto(basePath + "/first")
  await page.getByRole("button", { name: "Share", exact: true }).click()
  const dialog = page.getByRole("dialog", { name: "Share Plant overview" })
  await expect(dialog.getByRole("list", { name: "People and roles with access" })).toContainText("Dashboard operatorOwner")
  await dialog.getByRole("radio", { name: /Only the people and roles below/ }).click()
  await dialog.getByRole("combobox", { name: "Add people or roles", exact: true }).click()
  await page.getByRole("option", { name: "Shift supervisors · 6 members", exact: true }).click()
  await dialog.getByRole("combobox", { name: "Add people or roles", exact: true }).click()
  await page.getByRole("option", { name: "Pat Lee · pat@example.test", exact: true }).click()
  await dialog.getByRole("combobox", { name: "Access for Pat Lee", exact: true }).click()
  await page.getByRole("option", { name: "Can edit", exact: true }).click()
  await page.waitForFunction(() => document.getAnimations().length === 0)
  expect((await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa"]).analyze()).violations).toEqual([])
  await dialog.getByRole("button", { name: "Save sharing", exact: true }).click()
  await expect(page.getByText("Sharing updated")).toBeVisible()
  expect(saved).toEqual({
    access: "restricted",
    shares: [
      { type: "role", id: 7, level: "view" },
      { type: "user", id: 12, level: "edit" },
    ],
  })

  // The library marks restricted dashboards.
  await page.goto(basePath)
  await expect(page.getByRole("row", { name: /Plant overview/ })).toContainText("Restricted")
  expect(errors).toEqual([])
})

test("each person sees only what their dashboard access allows", async ({ page }) => {
  const { dashboards, errors } = await setup(page, false)
  Object.assign(dashboards[0], { access: "organization", abilities: { edit: true, share: false, delete: false } })
  Object.assign(dashboards[1], { access: "organization", abilities: { edit: false, share: false, delete: false } })
  const session = (view: boolean) => ({
    data: {
      id: 2, name: "Shared editor", email: "editor@example.test", email_verified_at: "2026-01-01", is_super_admin: false,
      capabilities: { platform_administration: false },
      organizations: [{ uuid: org, name: "Acme Manufacturing", slug: "acme", capabilities: { devices: { view: true, manage: false }, dashboards: { view, create: false, manage: false } } }],
    },
  })
  let canView = true
  await page.route("**/api/v1/me", (route) => route.fulfill({ json: session(canView) }))
  await page.route("**/api/v1/organizations/*/dashboards/secret", (route) => route.fulfill({ status: 403, json: { message: "You don't have access to this dashboard." } }))

  // Library: no creating; row menus follow each dashboard's abilities.
  await page.goto(basePath)
  await expect(page.getByRole("link", { name: "Plant overview", exact: true })).toBeVisible()
  await expect(page.getByRole("button", { name: "New dashboard" })).toHaveCount(0)
  await page.getByRole("button", { name: "Actions for Plant overview" }).click()
  await expect(page.getByRole("menuitem")).toHaveText(["Open", "Settings", "Move to folder", "Export JSON"])
  await page.keyboard.press("Escape")
  await page.getByRole("button", { name: "Actions for Utilities" }).click()
  await expect(page.getByRole("menuitem")).toHaveText(["Open", "Export JSON"])
  await page.keyboard.press("Escape")

  // Shared to edit: Edit, but no Share, Duplicate or Delete.
  await page.goto(basePath + "/first")
  await expect(page.getByRole("button", { name: "Edit dashboard", exact: true })).toBeVisible()
  await expect(page.getByRole("button", { name: "Share", exact: true })).toHaveCount(0)
  await expect(page.getByRole("button", { name: "Copy link", exact: true })).toBeVisible()
  await page.getByRole("button", { name: "More dashboard actions" }).click()
  await expect(page.getByRole("menuitem", { name: "Delete" })).toHaveCount(0)
  await expect(page.getByRole("menuitem", { name: "Duplicate" })).toHaveCount(0)
  await page.keyboard.press("Escape")

  // A restricted dashboard someone else owns explains itself.
  await page.goto(basePath + "/secret")
  await expect(page.getByText("You don't have access to this dashboard", { exact: true })).toBeVisible()
  await expect(page.getByRole("link", { name: "Back to Dashboards" })).toHaveCount(1)

  // Without dashboard access the section disappears from navigation.
  canView = false
  await page.goto(basePath)
  await expect(page.getByText("You can't open dashboards", { exact: true })).toBeVisible()
  await expect(page.getByRole("navigation").getByRole("link", { name: "Dashboards", exact: true })).toHaveCount(0)
  expect(errors).toEqual([])
})

test("plot zoom updates history and manual refresh keeps absolute bounds", async ({
  page,
}) => {
  const { calls, errors } = await setup(page)
  await page.goto(basePath + "/first")
  const plot = timeChart(page)
  await expect(plotted(page)).toBeVisible()
  const box = await plot.boundingBox()
  expect(box).not.toBeNull()
  await page.mouse.move(box!.x + 85, box!.y + 60)
  await page.mouse.down()
  await page.mouse.move(box!.x + box!.width - 70, box!.y + 60, { steps: 8 })
  await page.mouse.up()
  await expect(page).toHaveURL(/from=/)
  const before = calls.history
  const bounds = new URL(page.url()).searchParams
  await timeRange(page)
  await page
    .getByRole("button", { name: "Refresh dashboard", exact: true })
    .click()
  await expect.poll(() => calls.history).toBeGreaterThan(before)
  const after = new URL(page.url()).searchParams
  expect(after.get("from")).toBe(bounds.get("from"))
  expect(after.get("to")).toBe(bounds.get("to"))
  expect(calls.writes).toBe(0)
  expect(errors).toEqual([])
})

test("time charts on a dashboard share a crosshair by time, whatever their size", async ({ page }) => {
  const { dashboards, errors } = await setup(page)
  dashboards[0].widgets.push(panel("trend", "timeseries", "Temperature trend"))
  dashboards[0].layouts.lg!.push({ i: "trend", x: 0, y: 12, w: 4, h: 12 })
  await page.setViewportSize({ width: 1440, height: 1100 })
  await page.goto(basePath + "/first")
  const history = page.getByRole("img", { name: /^Temperature history/ })
  const trend = page.getByRole("img", { name: /^Temperature trend/ })
  await expect(history.locator('svg path[stroke-width="2"]').first()).toBeVisible()
  await expect(trend.locator('svg path[stroke-width="2"]').first()).toBeVisible()
  const box = (await history.boundingBox())!
  await page.mouse.move(box.x + box.width * 0.6, box.y + box.height / 2)
  const tip = history.locator(".chart-tooltip")
  const linked = trend.locator(".chart-tooltip")
  await expect(tip).toBeVisible()
  await expect(linked).toBeVisible()
  // The narrower chart shows the same moment, not the same pixel.
  const time = (await tip.innerText()).split("\n")[0]
  expect(time).not.toBe("")
  await expect(linked).toContainText(time)
  await page.mouse.move(2, 2)
  await expect(linked).toBeHidden()
  expect(errors).toEqual([])
})

// A row of GET workflows/alert-limits (spec 037) on the boiler room's temperature.
const alertLimit = (extra: Record<string, unknown> = {}) => ({
  workflow_uuid: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
  workflow_name: "Boiler safety",
  state: "running",
  device_uuid: deviceId,
  parameter_uuid: parameterId,
  role: "raise",
  operator: "gt",
  value: 22,
  unit: "C",
  aggregate: null,
  window_seconds: null,
  held_seconds: null,
  combined: false,
  ...extra,
})
/** Answers the alert limits request from `state`, which a test may change while the page is open. */
async function alertLimits(page: Page, state: { rows: unknown[]; status?: number; asked: number }) {
  await page.route("**/workflows/alert-limits**", (route) => {
    state.asked++
    return state.status && state.status !== 200
      ? route.fulfill({ status: state.status, json: { message: "Unavailable" } })
      : route.fulfill({ json: { data: state.rows, meta: { checked_at: new Date().toISOString() } } })
  })
}
/** The signed-in person, with the capabilities a test needs. */
async function person(page: Page, capabilities: Record<string, unknown>) {
  await page.route("**/api/v1/me", (route) =>
    route.fulfill({
      json: {
        data: {
          id: 1,
          name: "Dashboard operator",
          email: "operator@example.test",
          email_verified_at: "2026-01-01",
          is_super_admin: false,
          capabilities: { platform_administration: false },
          organizations: [{ uuid: org, name: "Acme Manufacturing", slug: "acme", capabilities }],
        },
      },
    }),
  )
}
const limitList = (page: Page) => page.getByRole("list", { name: "Alert limits, current rules" })
const lineLabel = (page: Page, text: string) =>
  page.getByRole("img", { name: /^Temperature history/ }).locator("svg text", { hasText: text })

test("a time series panel draws and lists the alert limits of running automations", async ({ page }) => {
  const { errors } = await setup(page)
  const state = {
    asked: 0,
    rows: [
      alertLimit({ aggregate: "average", window_seconds: 10, held_seconds: 300, combined: true }),
      alertLimit({ workflow_uuid: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", workflow_name: "Far limit", value: 500 }),
      alertLimit({ workflow_uuid: "cccccccc-cccc-4ccc-8ccc-cccccccccccc", workflow_name: "Paused rule", value: 21, state: "suspended" }),
      alertLimit({ workflow_uuid: "dddddddd-dddd-4ddd-8ddd-dddddddddddd", workflow_name: "Fahrenheit rule", value: 70, unit: "F" }),
      // Another parameter's limit is not this panel's.
      alertLimit({ workflow_name: "Pressure rule", parameter_uuid: secondParameter, value: 23 }),
    ],
  }
  await alertLimits(page, state)
  await page.goto(basePath + "/first")
  await expect(plotted(page)).toBeVisible()

  // Drawn on the chart with what it means; the others are listed only, each saying why.
  await expect(lineLabel(page, "Boiler safety > 22 C · 10 s average · for 5 min · with other conditions")).toBeVisible()
  for (const absent of ["Far limit", "Paused rule", "Fahrenheit rule", "Pressure rule"])
    await expect(lineLabel(page, absent)).toHaveCount(0)
  const rows = limitList(page).getByRole("listitem")
  await expect(rows).toHaveCount(4)
  await expect(rows.filter({ hasText: "Boiler safety" })).toContainText("> 22 C")
  await expect(rows.filter({ hasText: "Boiler safety" })).toContainText("10 s average · for 5 min · with other conditions")
  await expect(rows.filter({ hasText: "Far limit" })).toContainText("above the chart")
  await expect(rows.filter({ hasText: "Paused rule" })).toContainText("Suspended")
  await expect(rows.filter({ hasText: "Paused rule" })).toContainText("not checking")
  await expect(rows.filter({ hasText: "Fahrenheit rule" })).toContainText("not drawn: in F")
  await expect(limitList(page)).not.toContainText("Pressure rule")
  // The name is plain text for a person without automation access.
  await expect(limitList(page).getByRole("link")).toHaveCount(0)
  // One request for the whole dashboard.
  expect(state.asked).toBe(1)
  const audit = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa"]).include('[aria-label="Alert limits, current rules"]').analyze()
  expect(audit.violations.map((violation) => violation.id)).toEqual([])
  expect(errors).toEqual([])
})

test("the automation's name opens it for a person who may open automations", async ({ page }) => {
  await setup(page)
  await person(page, { devices: { manage: false, view: true }, automation: { view: true, manage: false, activate: false } })
  await alertLimits(page, { asked: 0, rows: [alertLimit()] })
  await page.goto(basePath + "/first")
  await expect(limitList(page).getByRole("link", { name: "Boiler safety" })).toHaveAttribute(
    "href",
    `/organizations/${org}/automation/aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa`,
  )
})

test("alert limits follow the automation, say when they are unavailable, and can be turned off", async ({ page }) => {
  const { dashboards } = await setup(page)
  const state: { asked: number; rows: unknown[]; status?: number } = { asked: 0, rows: [alertLimit()] }
  await alertLimits(page, state)
  await page.goto(basePath + "/first")
  await expect(lineLabel(page, "Boiler safety > 22 C")).toBeVisible()
  // The panel asks again by itself every 45 seconds; Refresh asks at once, with no reload.
  const refresh = async () => {
    const before = state.asked
    await (await timeRange(page)).getByRole("button", { name: "Refresh dashboard", exact: true }).click()
    await expect.poll(() => state.asked).toBeGreaterThan(before)
    await page.keyboard.press("Escape")
  }

  // The automation is activated with a new value: the line moves.
  state.rows = [alertLimit({ value: 23 })]
  await refresh()
  await expect(lineLabel(page, "Boiler safety > 23 C")).toBeVisible()
  await expect(lineLabel(page, "Boiler safety > 22 C")).toHaveCount(0)

  // Deactivated: the line and its row go. Activated again: they return.
  state.rows = []
  await refresh()
  await expect(lineLabel(page, "Boiler safety")).toHaveCount(0)
  await expect(limitList(page)).toHaveCount(0)
  state.rows = [alertLimit()]
  await refresh()
  await expect(lineLabel(page, "Boiler safety > 22 C")).toBeVisible()

  // The request and its one retry fail: no line is shown as current, and the panel says so; readings stay.
  state.status = 500
  const failed = state.asked
  await refresh()
  await expect(page.getByText("Alert limits are unavailable.")).toBeVisible()
  expect(state.asked).toBe(failed + 2)
  await expect(lineLabel(page, "Boiler safety")).toHaveCount(0)
  await expect(plotted(page)).toBeVisible()
  state.status = 200
  await refresh()
  await expect(lineLabel(page, "Boiler safety > 22 C")).toBeVisible()
  await expect(page.getByText("Alert limits are unavailable.")).toHaveCount(0)

  // Turned off for the panel: nothing is asked, drawn or listed.
  dashboards[0].widgets.find((widget) => widget.id === "chart")!.config.alert_limits = false
  const asked = state.asked
  await page.reload()
  await expect(plotted(page)).toBeVisible()
  await expect(lineLabel(page, "Boiler safety")).toHaveCount(0)
  await expect(limitList(page)).toHaveCount(0)
  expect(state.asked).toBe(asked)
})

test("a person who cannot view devices sees no alert limits and no message about them", async ({ page }) => {
  await setup(page)
  await person(page, { devices: { manage: false, view: false }, dashboards: { view: true, create: false, manage: false } })
  const state = { asked: 0, rows: [alertLimit()] }
  await alertLimits(page, state)
  await page.goto(basePath + "/first")
  await expect(plotted(page)).toBeVisible()
  await expect(limitList(page)).toHaveCount(0)
  await expect(page.getByText("Alert limits are unavailable.")).toHaveCount(0)
  expect(state.asked).toBe(0)
})

test("the panel editor turns alert limits off for one panel", async ({ page }) => {
  const { dashboards } = await setup(page)
  await alertLimits(page, { asked: 0, rows: [alertLimit()] })
  await page.goto(basePath + "/first?edit-panel=chart")
  const toggle = page.getByRole("switch", { name: "Show alert limits" })
  await expect(toggle).toBeChecked()
  await toggle.click()
  await page.getByRole("button", { name: "Apply to dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Save dashboard", exact: true }).click()
  await expect.poll(() => dashboards[0].widgets.find((widget) => widget.id === "chart")!.config.alert_limits).toBe(false)
  await expect(limitList(page)).toHaveCount(0)
})

test("a gauge writes its range limits outside the ring with the scale's ends under it, and the editor hides the limits", async ({ page }) => {
  const { dashboards } = await setup(page)
  dashboards[0].widgets.push({ ...panel("dial", "gauge", "Boiler gauge"), config: { sources: [structuredClone(source)], min: 0, max: 100 } })
  dashboards[0].layouts.lg!.push({ i: "dial", x: 0, y: 12, w: 6, h: 12 })
  await page.goto(basePath + "/first")
  const arc = page.getByRole("img", { name: "Temperature gauge" })
  const card = page.locator("[data-slot=widget-card]").filter({ hasText: "Boiler gauge" })
  const limits = card.locator("[data-gauge-limit]")
  await expect(limits).toHaveText(["10", "30", "80"])
  const box = (await arc.boundingBox())!
  // Each limit's value sits outside the ring: every corner of its text is further from
  // the arc's centre than the ring is. The ring is the widest circle in the chart.
  const ring = await arc.locator("svg path").evaluateAll((paths) => Math.max(...paths.map((path) => path.getBoundingClientRect().width)) / 2)
  const centreX = box.x + box.width / 2
  const ringTop = await arc.locator("svg path").evaluateAll((paths) => Math.min(...paths.map((path) => path.getBoundingClientRect().top)))
  const centreY = ringTop + ring
  for (const limit of await limits.all()) {
    const text = (await limit.boundingBox())!
    const nearest = Math.hypot(
      Math.max(text.x - centreX, 0, centreX - (text.x + text.width)),
      Math.max(text.y - centreY, 0, centreY - (text.y + text.height)),
    )
    expect(nearest).toBeGreaterThan(ring * 0.99)
  }
  // The scale's ends sit below the arc, clear of it, each under its own end.
  const low = (await card.getByText("0", { exact: true }).boundingBox())!
  const high = (await card.getByText("100", { exact: true }).boundingBox())!
  expect(low.y).toBeGreaterThanOrEqual(box.y + box.height)
  expect(high.y).toBeGreaterThanOrEqual(box.y + box.height)
  expect(low.x + low.width / 2).toBeLessThan(box.x + box.width / 2)
  expect(high.x + high.width / 2).toBeGreaterThan(box.x + box.width / 2)
  // Both stay inside the gauge's own width.
  expect(low.x).toBeGreaterThanOrEqual(box.x)
  expect(high.x + high.width).toBeLessThanOrEqual(box.x + box.width)

  await page.goto(basePath + "/first?edit-panel=dial")
  const toggle = page.getByRole("switch", { name: "Show range values" })
  await expect(toggle).toBeChecked()
  await toggle.click()
  await page.getByRole("button", { name: "Apply to dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Save dashboard", exact: true }).click()
  await expect.poll(() => dashboards[0].widgets.find((widget) => widget.id === "dial")!.config.range_labels).toBe(false)
  await expect(arc).toBeVisible()
  await expect(limits).toHaveCount(0)
})

test("relative charts poll in place without replacing rendered data", async ({
  page,
}) => {
  const { calls, errors } = await setup(page, true, { historyDelayMs: 500 })
  await page.goto(basePath + "/first?refresh=5")
  const chart = timeChart(page)
  await expect(chart).toBeVisible()
  const initialHistoryCalls = calls.history

  await expect
    .poll(() => calls.history, { timeout: 8000 })
    .toBeGreaterThan(initialHistoryCalls)
  await expect(chart).toBeVisible()
  expect(errors).toEqual([])
})

test("browser timezone rejects nonexistent daylight-saving input", async ({
  browser,
}) => {
  const context = await browser.newContext({ timezoneId: "America/Edmonton" })
  const page = await context.newPage()
  await setup(page)
  await page.goto(basePath + "/first")
  await (await timeRange(page)).getByRole("radio", { name: "Browser", exact: true }).click()
  await page.getByLabel("From", { exact: true }).fill("2026-03-08T02:30")
  await page.getByLabel("To", { exact: true }).fill("2026-03-08T04:00")
  await page
    .getByRole("button", { name: "Apply time range", exact: true })
    .click()
  await expect(page.getByRole("alert")).toContainText("Enter valid")
  await page.getByLabel("From", { exact: true }).fill("2026-03-08T01:30")
  await page
    .getByRole("button", { name: "Apply time range", exact: true })
    .click()
  await expect(page).toHaveURL(/from=2026-03-08T08/)
  await context.close()
})


test("workflow panels preview, persist, refresh failures and remain usable on mobile", async ({ page }, info) => {
  const { dashboards, calls, errors } = await setup(page)
  // Saved workflow location panels remain readable; new location panels use GPS maps.
  dashboards[0].widgets.push({ id: "legacy-location", type: "location", schema_version: 2, title: "Legacy location", description: "", config: { sources: [], workflow_uuid: "workflow-one" } })
  dashboards[0].layouts.lg.push({ i: "legacy-location", x: 0, y: 24, w: 6, h: 12 })
  let unavailable = false
  let locationReads = 0
  await page.route("**/workflows**", async route => {
    const path = new URL(route.request().url()).pathname
    if (path.endsWith("/location-overview")) {
      locationReads++
      return route.fulfill({ status: unavailable ? 503 : 200, json: unavailable
        ? { message: "Location evidence unavailable" }
        : { data: { workflow_name: "Pasture boundary", deployment_status: "inactive", snapshot: null } } })
    }
    if (path.endsWith("/alert-overview")) return route.fulfill({ json: { data: {
      workflow_name: "Pasture boundary", active: 1, unacknowledged_active: 0, total: 2,
      checked_at: new Date().toISOString(), recent: [
        { uuid: "alert-one", episode: 1, activated_at: new Date().toISOString(), cleared_at: null, acknowledged_at: new Date().toISOString() },
        { uuid: "alert-two", episode: 2, activated_at: new Date().toISOString(), cleared_at: new Date().toISOString(), acknowledged_at: null }
      ]
    } } })
    return route.fulfill({ json: { data: [{ uuid: "workflow-one", name: "Pasture boundary" }], meta: { current_page: 1, last_page: 1, total: 1 } } })
  })
  await page.goto(basePath + "/first")
  await page.getByRole("button", { name: "Edit dashboard", exact: true }).click()
  for (const type of ["Alerts"]) {
    await page.getByRole("button", { name: "Add panel", exact: true }).click()
    await addOther(page, type)
    await expect(page.getByRole("button", { name: "Apply to dashboard", exact: true })).toBeDisabled()
    await page.getByRole("combobox", { name: "Workflow", exact: true }).click()
    await page.getByRole("option", { name: "Pasture boundary", exact: true }).click()
    await expect(page.getByText("1 active", { exact: true })).toBeVisible()
    await page.getByRole("button", { name: "Apply to dashboard", exact: true }).click()
  }
  expect(calls.writes).toBe(0)
  await page.getByRole("button", { name: "Save dashboard", exact: true }).click()
  await expect.poll(() => calls.writes).toBe(1)
  expect(dashboards[0].widgets.slice(-2).map(w => w.config)).toEqual([
    { sources: [], workflow_uuid: "workflow-one" }, { sources: [], workflow_uuid: "workflow-one" }
  ])
  await page.reload()
  await expect(page.getByText("No applied workflow", { exact: true })).toBeVisible()
  await expect(page.getByText("0 active, unacknowledged", { exact: true })).toBeVisible()
  await expect(page.getByText("Cleared", { exact: true })).toBeVisible()
  await page.screenshot({ fullPage: true })
  await page.screenshot({ path: info.outputPath("workflow-panels-desktop.png") })
  const before = locationReads
  unavailable = true
  await timeRange(page)
  await page.getByRole("button", { name: "Refresh dashboard", exact: true }).click()
  await expect.poll(() => locationReads).toBeGreaterThan(before)
  await expect(page.getByRole("button", { name: "Retry location" })).toBeVisible()
  await expect(page.getByText("No applied workflow", { exact: true })).toHaveCount(0)
  await expect(page.getByText("1 active", { exact: true })).toBeVisible()
  unavailable = false
  await page.getByRole("button", { name: "Retry location" }).click()
  await expect(page.getByText("No applied workflow", { exact: true })).toBeVisible()
  // Phones read workflow panels; editing needs a larger screen (spec 033, FR-006).
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(page.getByRole("button", { name: "Edit dashboard", exact: true })).toHaveCount(0)
  await page.getByRole("button", { name: "More actions", exact: true }).click()
  await expect(page.getByText("Editing needs a larger screen", { exact: true })).toBeVisible()
  await page.keyboard.press("Escape")
  await expect(page.getByText("No applied workflow", { exact: true })).toBeVisible()
  await expect(page.getByText("1 active", { exact: true }).first()).toBeVisible()
  // The closing picker fades out; scan once no animation is running.
  await page.waitForFunction(() => document.getAnimations().length === 0)
  const audit = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa"]).analyze()
  expect(audit.violations.map(v => ({ id: v.id, nodes: v.nodes.map(n => n.target) }))).toEqual([])
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true)
  await page.screenshot({ path: info.outputPath("workflow-panels-mobile.png"), fullPage: true })
  expect(errors).toEqual([])
})


test("location marker expires with polling paused and newer incomplete evidence stays unknown", async ({ page }) => {
  const { dashboards } = await setup(page)
  dashboards[0].widgets = [{ id: "location", type: "location", schema_version: 2, title: "Location", description: "", config: { sources: [], workflow_uuid: "workflow-one" } }]
  dashboards[0].layouts = { lg: [{ i: "location", x: 0, y: 0, w: 6, h: 20 }] }
  let incomplete = false
  await page.route("**/workflows/workflow-one/location-overview", route => {
    const now = new Date().toISOString()
    return route.fulfill({ json: { data: { workflow_name: "Boundary", deployment_status: "applied", snapshot: {
      evaluated_at: now, max_age_seconds: 3,
      geometry: { coordinates: [[[-115,51],[-113,51],[-113,52],[-115,52],[-115,51]]] },
      fix: { event_id: "event-one", status: incomplete ? "unknown" : "valid", reason: incomplete ? "incomplete_event" : "valid", observed_at: now, received_at: now, historical: false, point: incomplete ? null : { latitude: 51.5, longitude: -114.1, accuracy_metres: null } },
      execution: { enabled: true, stopped_reason: null, consumer_healthy: true, state: { last_event_id: "event-one", condition: "inside", active: false, expires_at: new Date(Date.now()+3000).toISOString() } }
    } } } })
  })
  await page.goto(basePath + "/first")
  await expect(page.getByRole("img", { name: "Geofence outline and reported location", exact: true })).toBeVisible()
  await expect(page.getByText("51.500000", { exact: true })).toBeVisible()
  await expect(page.getByText("Unknown location", { exact: true })).toBeVisible({ timeout: 8000 })
  await expect(page.getByRole("img", { name: "Geofence outline; no current location marker", exact: true })).toBeVisible()
  incomplete = true
  await timeRange(page)
  await page.getByRole("button", { name: "Refresh dashboard", exact: true }).click()
  await expect(page.getByText("incomplete event", { exact: true })).toBeVisible()
  await expect(page.getByText("51.500000", { exact: true })).toHaveCount(0)
})


test("chart labels survive repeated layout changes, full-page capture and refresh", async ({ page }) => {
  const { errors, calls } = await setup(page)
  await page.goto(basePath + "/first")
  for (const width of [1440, 1000, 390, 1440]) {
    await page.setViewportSize({width, height: 900})
    await expect(page.getByRole("list", {name: "Chart legend"})).toContainText("Temperature")
    await expect(plotted(page)).toBeVisible()
    await expect.poll(() => page.locator(".react-grid-item").evaluateAll(items =>
      items.every(item => getComputedStyle(item).transitionDuration === "0s")
    )).toBe(true)
    await page.screenshot({fullPage: true})
    const before = calls.history
    // Refresh is in the Time range popover at every width.
    await timeRange(page)
    await page.getByRole("button", {name: "Refresh dashboard", exact: true}).click()
    await expect.poll(() => calls.history).toBeGreaterThan(before)
    await page.keyboard.press("Escape")
  }
  expect(errors).toEqual([])
})

test("enabling a primary button restores full contrast immediately", async ({page}) => {
  await setup(page)
  await page.goto(basePath + "/first")
  await page.getByRole("button", {name: "Edit dashboard", exact: true}).click()
  const save = page.getByRole("button", {name: "Save dashboard", exact: true})
  await expect(save).toBeDisabled()
  await expect(save).toHaveCSS("opacity", "0.5")
  // Sample the first painted frame after enabling, not the end of a transition.
  await save.evaluate(button => {
    (window as any).__enabledOpacity = null
    new MutationObserver((_, observer) => {
      if (!(button as HTMLButtonElement).disabled) {
        observer.disconnect()
        requestAnimationFrame(() => { (window as any).__enabledOpacity = getComputedStyle(button).opacity })
      }
    }).observe(button, {attributes: true, attributeFilter: ["disabled"]})
  })
  await page.getByRole("button", {name: "Dashboard settings", exact: true}).click()
  await page.getByLabel("Dashboard name", {exact: true}).fill("Changed name")
  await expect.poll(() => page.evaluate(() => (window as any).__enabledOpacity)).not.toBeNull()
  expect(await page.evaluate(() => (window as any).__enabledOpacity)).toBe("1")
})

test("editor links open saved panels and drop unknown ones", async ({
  page,
}) => {
  const { calls, errors } = await setup(page)
  await page.goto(basePath + "/first?edit-panel=chart")
  await expect(
    page.getByRole("heading", { name: "Edit Time series panel", level: 1 }),
  ).toBeVisible()
  await expect(page.getByLabel("Panel title", { exact: true })).toHaveValue(
    "Temperature history",
  )
  await page.getByRole("button", { name: "Cancel", exact: true }).click()
  await expect(page).not.toHaveURL(/edit-panel/)
  await expect(
    page.getByRole("button", { name: "Save dashboard", exact: true }),
  ).toBeVisible()
  await page.goto(basePath + "/first?edit-panel=missing")
  await expect(page).not.toHaveURL(/edit-panel/)
  await expect(
    page.getByRole("button", { name: "Edit dashboard", exact: true }),
  ).toBeVisible()
  expect(calls.writes).toBe(0)
  expect(errors).toEqual([])
})

test("a save that failed on leaving is not brought up the next time a person leaves", async ({ page }) => {
  const { calls, errors } = await setup(page)
  await page.goto(basePath + "/first")
  const devices = page.getByRole("navigation", { name: "Workspace" }).getByRole("link", { name: "Devices", exact: true })
  const ask = page.getByRole("alertdialog", { name: "Leave without saving?" })
  async function rename() {
    await page.getByRole("button", { name: "Edit dashboard", exact: true }).click()
    await page.getByRole("button", { name: "Dashboard settings", exact: true }).click()
    await page.getByLabel("Dashboard name", { exact: true }).fill("Local draft")
    await page.getByRole("button", { name: "Close", exact: true }).click()
    await devices.click()
  }
  await rename()
  calls.conflict = true
  await ask.getByRole("button", { name: "Save and leave" }).click()
  await expect(ask.getByText("Saving did not complete.", { exact: false })).toBeVisible()
  await ask.getByRole("button", { name: "Discard and leave" }).click()
  await expect(page.getByRole("heading", { name: "Devices", exact: true, level: 1 })).toBeVisible()
  await page.goBack()
  await rename()
  await expect(ask).toBeVisible()
  await expect(ask.getByText("Saving did not complete.", { exact: false })).toHaveCount(0)
  expect(errors).toEqual([])
})

test("panel exports, kiosk, new panel types, editor back and undo", async ({
  page,
}) => {
  const { dashboards, calls, errors } = await setup(page)
  await page.goto(basePath + "/first")
  await expect(plotted(page)).toBeVisible()
  const download = page.waitForEvent("download")
  await menu(page, "Temperature history")
  await page.getByRole("menuitem", { name: "Download CSV", exact: true }).click()
  expect((await download).suggestedFilename()).toBe("temperature-history.csv")
  await menu(page)
  await page.getByRole("menuitemradio", { name: "Table", exact: true }).click()
  await expect(page.getByRole("columnheader", { name: "Band" })).toBeVisible()

  const header = page.locator('[data-slot="page-header"]').first()
  await expect(header.getByRole("button", { name: "Assistant", exact: true })).toBeVisible()
  await expect(header.getByRole("button", { name: "Help", exact: true })).toBeVisible()
  await page.getByRole("button", { name: "Kiosk", exact: true }).click()
  await expect(page).toHaveURL(/kiosk=1/)
  // Focus moves into kiosk and the shell behind it is inert.
  await expect(page.locator("[data-kiosk]")).toBeFocused()
  await expect(page.locator("#root")).toHaveAttribute("inert", "")
  await expect(page.getByRole("button", { name: "Exit kiosk" })).toBeVisible()
  // The kiosk header leaves out the Assistant and Help.
  const kioskView = page.locator("[data-kiosk]")
  await expect(kioskView.getByRole("button", { name: "Assistant", exact: true })).toHaveCount(0)
  await expect(kioskView.getByRole("button", { name: "Help", exact: true })).toHaveCount(0)
  // Kiosk keeps the time range: a quick range applies, and Escape closes the popover first.
  const kioskRange = await timeRange(page)
  await kioskRange.getByRole("radio", { name: "Last 24 hours", exact: true }).click()
  await expect(page).toHaveURL(/range=24h/)
  await page.keyboard.press("Escape")
  await expect(kioskRange).toBeHidden()
  await expect(page).toHaveURL(/kiosk=1/)
  await page.keyboard.press("Escape")
  await expect(page).not.toHaveURL(/kiosk=1/)
  await expect(page.getByRole("button", { name: "Kiosk", exact: true })).toBeFocused()
  await expect(page.locator("#root")).not.toHaveAttribute("inert")
  await expect(header.getByRole("button", { name: "Assistant", exact: true })).toBeVisible()

  await page.getByRole("button", { name: "Edit dashboard", exact: true }).click()
  await page.getByRole("button", { name: "Add panel", exact: true }).click()
  await addOther(page, "Text")
  await page.getByLabel("Text", { exact: true }).fill("<b>Call Ext 4410</b>")
  await page.getByRole("button", { name: "Apply to dashboard", exact: true }).click()
  // Stored as plain text and rendered as text, never as HTML.
  await expect(page.getByText("<b>Call Ext 4410</b>", { exact: true })).toBeVisible()
  await expect(page.locator("b", { hasText: "Call Ext 4410" })).toHaveCount(0)

  await page.getByRole("button", { name: "Add panel", exact: true }).click()
  const dialog = await chooseParameters(page, [/^Temperature/])
  // Without a profile range the gauge is not suggested but stays one pick away.
  await expect(dialog.getByRole("article", { name: "Status suggestion" })).toContainText("Best fit")
  await expect(dialog.getByRole("article", { name: "Gauge suggestion" })).toHaveCount(0)
  await dialog.getByRole("combobox", { name: "Visualization: Status" }).click()
  await page.getByRole("option", { name: /^Gauge/ }).click()
  await expect(page.getByRole("combobox", { name: "Visualization: Gauge" })).toBeVisible()
  await page.getByLabel("Maximum", { exact: true }).fill("40")
  await page.getByRole("button", { name: "Apply to dashboard", exact: true }).click()
  await expect(page.getByRole("meter", { name: "Temperature" })).toHaveAttribute(
    "aria-valuenow",
    "23.5",
  )

  // The editor is a page of its own; Back returns to edit mode with the draft.
  await menu(page)
  await page.getByRole("menuitem", { name: "Edit panel", exact: true }).click()
  await expect(page).toHaveURL(/edit-panel=status/)
  await page.getByRole("link", { name: "Back to Plant overview", exact: true }).click()
  await expect(page).not.toHaveURL(/edit-panel/)
  await expect(page.getByText("Unsaved changes", { exact: true })).toBeVisible()

  await menu(page, "Text")
  await page.getByRole("menuitem", { name: "Remove panel", exact: true }).click()
  await expect(page.getByText("<b>Call Ext 4410</b>", { exact: true })).toHaveCount(0)
  await page.getByRole("button", { name: "Undo", exact: true }).click()
  await expect(page.getByText("<b>Call Ext 4410</b>", { exact: true })).toBeVisible()

  expect(calls.writes).toBe(0)
  await page.getByRole("button", { name: "Save dashboard", exact: true }).click()
  await expect.poll(() => calls.writes).toBe(1)
  const widgets = dashboards[0].widgets
  expect(widgets.find((w) => w.type === "text")?.config).toEqual({
    sources: [],
    text: "<b>Call Ext 4410</b>",
  })
  expect(widgets.find((w) => w.type === "gauge")?.config).toMatchObject({
    min: 0,
    max: 40,
  })
  expect(errors).toEqual([])
})

// Library: setup() plus star, duplicate, delete, device list and profile groups.
async function library(page: Page, manage = true) {
  const state = await setup(page, manage)
  const { dashboards } = state
  Object.assign(dashboards[0], {
    tags: ["energy", "boiler"],
    folder: "Plant floor",
    starred: true,
    last_viewed_at: new Date(Date.now() - 60000).toISOString(),
  })
  Object.assign(dashboards[1], {
    created_by: 2,
    created_by_name: "Someone else",
    updated_at: "2026-09-05T00:00:00Z",
  })
  const writes: { method: string; path: string; body: Record<string, unknown> }[] = []
  await page.route("**/api/**", async (route) => {
    const request = route.request(),
      method = request.method(),
      path = new URL(request.url()).pathname
    const json = (data: unknown, status = 200) =>
      route.fulfill({ status, json: data })
    const body = request.postDataJSON()
    if (method !== "GET") writes.push({ method, path, body })
    const match = /\/dashboards\/([^/]+)(?:\/(star|duplicate))?$/.exec(path)
    const index = match ? dashboards.findIndex((d) => d.uuid === match[1]) : -1
    if (match?.[2] === "star") {
      dashboards[index].starred = body.starred === true
      return json({ data: dashboards[index] })
    }
    if (match?.[2] === "duplicate") {
      const copy = {
        ...structuredClone(dashboards[index]),
        uuid: `copy-${dashboards.length}`,
        name: String(body.name),
        starred: false,
        last_viewed_at: null,
      }
      dashboards.push(copy)
      return json({ data: copy }, 201)
    }
    if (match && method === "DELETE") {
      dashboards.splice(index, 1)
      return route.fulfill({ status: 204 })
    }
    if (path.endsWith("/dashboards") && method === "POST" && body.name === "Rejected import")
      return json(
        {
          message: "The given data was invalid.",
          errors: {
            "widgets.0.config.sources.0.device_uuid": [
              "Choose a device in this organization.",
            ],
          },
        },
        422,
      )
    if (path.endsWith("/devices"))
      return json({
        data: [
          {
            uuid: deviceId,
            name: "Boiler room",
            code: "boiler-1",
            profile: { uuid: "profile-1", name: "Boiler profile", revision: 2 },
          },
          { uuid: "other", name: "Other device", code: "other-1", profile: null },
        ],
        meta: { current_page: 1, last_page: 1, total: 2 },
      })
    if (path.endsWith("/device-profiles/profile-1"))
      return json({
        data: {
          uuid: "profile-1",
          parameter_groups: [{ uuid: "g1", label: "Temperatures" }],
          parameters: [parameterId, secondParameter].map((uuid) => ({
            uuid,
            parameter_group_uuid: "g1",
          })),
        },
      })
    return route.fallback()
  })
  return { ...state, writes }
}

async function downloaded(page: Page, click: () => Promise<void>) {
  const { readFile } = await import("node:fs/promises")
  const event = page.waitForEvent("download")
  await click()
  const file = await event
  return {
    name: file.suggestedFilename(),
    data: JSON.parse(await readFile(await file.path(), "utf8")),
  }
}

test("library views, filters, stars and row actions", async ({ page }) => {
  const { dashboards, writes, calls, errors } = await library(page)
  await page.goto(basePath)
  const views = page.getByRole("radiogroup", { name: "View" })
  const plant = page.getByRole("link", { name: "Plant overview", exact: true })
  const utilities = page.getByRole("link", { name: "Utilities", exact: true })
  await expect(plant).toBeVisible()
  await expect(utilities).toBeVisible()
  await expect(page.getByRole("heading", { name: "Dashboards", level: 1 })).toBeVisible()
  // The library is a normal collection: views with counts in the toolbar, rows in a panel, no side rail.
  await expect(page.getByRole("navigation", { name: "Dashboard views" })).toHaveCount(0)
  await expect(views.getByRole("radio", { name: "All 2" })).toBeChecked()
  const scan = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa"]).analyze()
  expect(scan.violations).toEqual([])

  await views.getByRole("radio", { name: /^Starred/ }).click()
  await expect(page).toHaveURL(/view=starred/)
  await expect(utilities).toHaveCount(0)
  await views.getByRole("radio", { name: /^Created by me/ }).click()
  await expect(plant).toBeVisible()
  await expect(utilities).toHaveCount(0)
  await views.getByRole("radio", { name: /^All/ }).click()
  await expect(page).not.toHaveURL(/view=/)

  // Folders are a filter like any other, with Unfiled for dashboards outside every folder.
  await page.getByRole("button", { name: "Filters" }).click()
  await page.getByRole("combobox", { name: "Folder" }).click()
  await page.getByRole("option", { name: "Unfiled" }).click()
  // The picker closes and hands focus back first; then Escape closes Filters.
  await expect(page.getByRole("combobox", { name: "Folder", exact: true })).toBeFocused()
  await page.keyboard.press("Escape")
  await expect(page.getByRole("button", { name: "Filters, 1 active" })).toHaveAttribute("aria-expanded", "false")
  await expect(page).toHaveURL(/folder=__unfiled__/)
  await expect(page.getByRole("group", { name: "Active filters" })).toContainText("Folder: Unfiled")
  await expect(plant).toHaveCount(0)
  await expect(utilities).toBeVisible()
  await page.getByRole("group", { name: "Active filters" }).getByRole("button", { name: "Remove Folder filter" }).click()
  await expect(plant).toBeVisible()

  const search = page.getByRole("searchbox", { name: "Search dashboards" })
  await search.fill("boiler room")
  await expect(utilities).toHaveCount(0)
  await search.fill("nothing like this")
  await expect(page.getByText("No matching dashboards")).toBeVisible()
  await page.getByRole("button", { name: "Clear filters" }).click()
  await expect(utilities).toBeVisible()
  await page.getByRole("button", { name: "Filters" }).click()
  await page.getByRole("combobox", { name: "Tags" }).click()
  await page.getByRole("option", { name: "energy" }).click()
  await page.keyboard.press("Escape")
  await expect(page).toHaveURL(/tag=energy/)
  await expect(page.getByRole("group", { name: "Active filters" })).toContainText("Tags: energy")
  await expect(utilities).toHaveCount(0)
  await page.goto(basePath + "?sort=name")

  await page.getByRole("button", { name: "Star Utilities" }).click()
  await expect(page.getByRole("button", { name: "Star Utilities" })).toHaveAttribute(
    "aria-pressed",
    "true",
  )
  expect(dashboards[1].starred).toBe(true)

  await page.getByRole("button", { name: "Actions for Utilities" }).click()
  await page.getByRole("menuitem", { name: "Settings" }).click()
  const dialog = page.getByRole("dialog")
  await dialog.getByLabel("Dashboard name").fill("Utilities east")
  await dialog.getByLabel("Tags").fill("water, Water, power")
  await dialog.getByLabel("Folder").fill("Plant floor")
  calls.conflict = true
  await dialog.getByRole("button", { name: "Save settings" }).click()
  await expect(dialog.getByText("This dashboard changed since the list loaded.")).toBeVisible()
  calls.conflict = false
  await dialog.getByRole("button", { name: "Reload dashboards" }).click()
  await expect(dialog.getByLabel("Tags")).toHaveValue("water, Water, power")
  await dialog.getByRole("button", { name: "Save settings" }).click()
  await expect(page.getByRole("link", { name: "Utilities east", exact: true })).toBeVisible()
  expect(writes.at(-1)).toMatchObject({
    method: "PUT",
    path: expect.stringMatching(/dashboards\/second$/),
    body: { revision: 1, tags: ["water", "power"], folder: "Plant floor", name: "Utilities east" },
  })

  await page.getByRole("button", { name: "Actions for Plant overview" }).click()
  await page.getByRole("menuitem", { name: "Move to folder" }).click()
  await dialog.getByLabel("Folder").fill("Energy")
  await dialog.getByRole("button", { name: "Move" }).click()
  await expect(page.getByRole("row", { name: /Plant overview/ })).toContainText("Energy")

  await page.getByRole("button", { name: "Actions for Plant overview" }).click()
  await page.getByRole("menuitem", { name: "Duplicate" }).click()
  await dialog.getByRole("button", { name: "Duplicate" }).click()
  await expect(page.getByRole("link", { name: "Plant overview copy", exact: true })).toBeVisible()
  expect(dashboards).toHaveLength(3)

  const single = await downloaded(page, async () => {
    await page.getByRole("button", { name: "Actions for Plant overview", exact: true }).click()
    await page.getByRole("menuitem", { name: "Export JSON" }).click()
  })
  expect(single.name).toBe("plant-overview.json")
  expect(Object.keys(single.data).sort()).toEqual(
    ["defaults", "folder", "layouts", "name", "row_height", "tags", "widgets"],
  )
  expect(single.data.row_height).toBe(24)
  expect(single.data.widgets).toHaveLength(2)

  await page.getByRole("checkbox", { name: "Select all rows on this page" }).click()
  await expect(page.getByText("3 dashboards selected")).toBeVisible()
  const bulk = await downloaded(page, async () => {
    await page.getByRole("button", { name: "Bulk actions" }).click()
    await page.getByRole("menuitem", { name: "Export JSON" }).click()
  })
  expect(bulk.name).toBe("dashboards.json")
  expect(bulk.data).toHaveLength(3)
  await page.getByRole("button", { name: "Bulk actions" }).click()
  await page.getByRole("menuitem", { name: "Delete", exact: true }).click()
  await expect(page.getByRole("alertdialog")).toContainText("Delete 3 dashboards?")
  await page.getByRole("button", { name: "Delete dashboards" }).click()
  await expect(page.getByText("No dashboards yet")).toBeVisible()
  expect(dashboards).toHaveLength(0)
  await page.getByRole("button", { name: "Browse templates" }).click()
  await expect(page.getByRole("dialog", { name: "New dashboard from a template" })).toBeVisible()
  expect(errors).toEqual([])
})

test("a dashboard from a device profile finds devices past the first five hundred", async ({ page }) => {
  const { errors } = await library(page)
  const devices = Array.from({ length: 510 }, (_, index) => ({
    uuid: `device-${index + 1}`,
    code: `device-${index + 1}`,
    name: `Device ${index + 1}`,
    profile: index < 509 ? { uuid: "common", name: "Common profile", revision: 1 } : { uuid: "last", name: "Last device's profile", revision: 1 },
  }))
  await page.route("**/devices?*", (route) => {
    const query = new URL(route.request().url()).searchParams
    // As the API does: 25 a page unless asked for more, and never more than 100.
    const size = Math.min(Number(query.get("per_page") ?? 25), 100)
    const current = Number(query.get("page") ?? 1)
    return route.fulfill({ json: { data: devices.slice((current - 1) * size, current * size), meta: { current_page: current, last_page: Math.ceil(devices.length / size), total: devices.length } } })
  })
  await page.goto(basePath)
  await page.getByRole("button", { name: "More ways to create a dashboard" }).click()
  await page.getByRole("menuitem", { name: "From device profile" }).click()
  await page.getByRole("dialog").getByRole("combobox", { name: "Device profile" }).click()
  await expect(page.getByRole("option", { name: "Last device's profile" })).toBeVisible()
  expect(errors).toEqual([])
})

test("the devices to choose for a dashboard stop at a hundred rows, and the search finds the rest", async ({ page }) => {
  const { errors } = await library(page)
  const devices = Array.from({ length: 250 }, (_, index) => ({
    uuid: `device-${index + 1}`,
    code: `code-${index + 1}`,
    name: `Meter ${index + 1}`,
    profile: { uuid: "common", name: "Common profile", revision: 1 },
  }))
  await page.route("**/devices?*", (route) => {
    const query = new URL(route.request().url()).searchParams
    const size = Math.min(Number(query.get("per_page") ?? 25), 100)
    const current = Number(query.get("page") ?? 1)
    return route.fulfill({ json: { data: devices.slice((current - 1) * size, current * size), meta: { current_page: current, last_page: Math.ceil(devices.length / size), total: devices.length } } })
  })
  await page.route("**/devices/device-*", (route) => {
    const device = devices.find((one) => route.request().url().endsWith(`/${one.uuid}`))
    return route.fulfill({ json: { data: { ...device, configurations: [], tags: [] } } })
  })
  await page.goto(basePath)
  await page.getByRole("button", { name: "More ways to create a dashboard" }).click()
  await page.getByRole("menuitem", { name: "From device profile" }).click()
  const dialog = page.getByRole("dialog")
  await dialog.getByRole("combobox", { name: "Device profile" }).click()
  await page.getByRole("option", { name: "Common profile" }).click()

  const rows = dialog.getByRole("group", { name: /^Devices/ }).getByRole("checkbox")
  await expect(rows).toHaveCount(100)
  await expect(dialog.getByText("150 more devices. Search to find them.")).toBeVisible()
  const search = dialog.getByRole("searchbox", { name: "Search devices" })
  await search.fill("Meter 1")
  // Meter 1, 10 to 19 and 100 to 199.
  await expect(dialog.getByText("11 more devices match. Search for more of the name to find them.")).toBeVisible()
  await search.fill("code-250")
  await expect(rows).toHaveCount(1)
  await expect(dialog.getByText(/more devices/)).toHaveCount(0)
  await dialog.getByRole("checkbox", { name: /Meter 250/ }).click()
  await search.fill("")
  await expect(dialog.getByRole("group", { name: "Devices 2" })).toBeVisible()
  // Chosen ones stay in sight, so they can be taken out again.
  await expect(dialog.getByRole("checkbox", { name: /Meter 250/ })).toBeChecked()
  expect(errors).toEqual([])
})

test("new dashboards from a device profile, a template and imported JSON", async ({ page }) => {
  const { dashboards, writes, errors } = await library(page)
  await page.goto(basePath)
  const more = page.getByRole("button", { name: "More ways to create a dashboard" })
  await more.click()
  await page.getByRole("menuitem", { name: "From device profile" }).click()
  const dialog = page.getByRole("dialog")
  await dialog.getByRole("combobox", { name: "Device profile" }).click()
  await page.getByRole("option", { name: "Boiler profile" }).click()
  await expect(dialog.getByRole("checkbox", { name: /Boiler room/ })).toBeChecked()
  const panels = dialog.getByRole("list", { name: "Generated panels" })
  await expect(panels.getByRole("listitem")).toHaveCount(5)
  await dialog.getByRole("checkbox", { name: /Latest values/ }).click()
  await expect(dialog.getByLabel("Dashboard name")).toHaveValue("Boiler profile overview")
  const scan = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa"]).analyze()
  expect(scan.violations).toEqual([])
  await dialog.getByRole("button", { name: "Create dashboard" }).click()
  await expect(page).toHaveURL(/dashboards\/created-2$/)
  const fromProfile = dashboards[2]
  expect(fromProfile.widgets.map((w) => [w.type, w.title, w.config.sources.length])).toEqual([
    ["status", "Temperatures", 2],
    ["timeseries", "Temperatures (C)", 2],
    // The ungrouped energy counter becomes usage per period, not a running-total line.
    ["consumption", "Usage (kWh)", 1],
    ["controls", "Controls", 2],
  ])
  expect(fromProfile.layouts.lg?.map((l) => l.i)).toEqual(fromProfile.widgets.map((w) => w.id))

  // Templates open from the header menu; the old ?view=templates link opens the same picker.
  await page.goto(basePath)
  await more.click()
  await page.getByRole("menuitem", { name: "From template" }).click()
  const picker = page.getByRole("dialog", { name: "New dashboard from a template" })
  await expect(picker.getByRole("list", { name: "Templates" }).getByRole("listitem")).toHaveCount(4)
  await page.keyboard.press("Escape")
  await page.goto(basePath + "?view=templates")
  await expect(picker).toBeVisible()
  await expect(page).not.toHaveURL(/view=templates/)
  await page.getByRole("button", { name: "Use template RGB light controls" }).click()
  await expect(dialog.getByRole("list", { name: "Generated panels" })).toHaveCount(0)
  await dialog.getByRole("checkbox", { name: /Boiler room/ }).click()
  await expect(dialog.getByRole("list", { name: "Generated panels" }).getByRole("listitem")).toHaveCount(3)
  await dialog.getByLabel("Folder").fill("Lighting")
  await dialog.getByRole("button", { name: "Create dashboard" }).click()
  await expect(page).toHaveURL(/dashboards\/created-3$/)
  expect(dashboards[3]).toMatchObject({ name: "RGB light controls", folder: "Lighting" })
  expect(dashboards[3].widgets.map((w) => w.type)).toEqual([
    "controls",
    "state_history",
    "color_history",
  ])

  await page.goto(basePath)
  await more.click()
  await page.getByRole("menuitem", { name: "Import JSON" }).click()
  const file = dialog.getByLabel("JSON file")
  const upload = (name: string, data: unknown) =>
    file.setInputFiles({
      name,
      mimeType: "application/json",
      buffer: Buffer.from(typeof data === "string" ? data : JSON.stringify(data)),
    })
  await file.setInputFiles({
    name: "huge.json",
    mimeType: "application/json",
    buffer: Buffer.alloc(2 * 1024 * 1024 + 1, " "),
  })
  await expect(dialog.getByRole("alert")).toContainText("Choose a file of 2 MB or less.")
  await upload("bad.json", { name: "", widgets: {} })
  await expect(dialog.getByRole("alert")).toContainText("name must be text of 1 to 120 characters.")
  await upload("nested.json", {
    name: "Nested",
    widgets: [{ id: "t", schema_version: 2, type: "text", title: "Notes", config: { sources: [], text: { html: "<b>" } } }],
  })
  await expect(dialog.getByRole("alert")).toContainText(
    "Panel 1 (Notes) · config.text must be text of 1 to 4000 characters.",
  )
  await expect(dialog.getByRole("button", { name: "Import" })).toBeDisabled()
  const exported = {
    name: "Rejected import",
    widgets: [structuredClone(dashboards[0].widgets[0])],
    layouts: {},
    defaults: dashboards[0].defaults,
    tags: [],
    folder: null,
  }
  await upload("rejected.json", exported)
  await dialog.getByRole("button", { name: "Import" }).click()
  await expect(dialog.getByRole("alert")).toContainText(
    "Panel 1 (Current temperature) · config.sources.0.device_uuid: Choose a device in this organization.",
  )
  const before = dashboards.length
  await upload("two.json", [
    { ...exported, name: "Imported A" },
    { ...exported, name: "Imported B" },
  ])
  await dialog.getByRole("button", { name: "Import 2 dashboards" }).click()
  await expect(page.getByRole("link", { name: "Imported B", exact: true })).toBeVisible()
  expect(dashboards.length).toBe(before + 2)
  expect(writes.filter((w) => w.method === "POST").map((w) => w.body?.name)).toEqual([
    "Boiler profile overview",
    "RGB light controls",
    "Rejected import",
    "Imported A",
    "Imported B",
  ])
  expect(errors).toEqual([])
})

test("viewers browse the library without create or manage actions", async ({ page }, info) => {
  const { dashboards, errors } = await library(page, false)
  await page.goto(basePath + "?view=templates")
  await expect(page.getByRole("link", { name: "Plant overview", exact: true })).toBeVisible()
  await expect(page.getByRole("button", { name: "New dashboard" })).toHaveCount(0)
  await expect(page.getByRole("dialog")).toHaveCount(0)
  await expect(page).not.toHaveURL(/view=templates/)
  await page.getByRole("button", { name: "Actions for Utilities" }).click()
  await expect(page.getByRole("menuitem")).toHaveText(["Open", "Export JSON"])
  await page.keyboard.press("Escape")
  await page.getByRole("button", { name: "Star Utilities" }).click()
  await expect.poll(() => dashboards[1].starred).toBe(true)

  await page.setViewportSize({ width: 390, height: 844 })
  await expect
    .poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1))
    .toBe(true)
  await page.screenshot({ path: info.outputPath("library-mobile.png") })
  dashboards.splice(0)
  await page.reload()
  await expect(page.getByText("No dashboards yet")).toBeVisible()
  await expect(
    page.getByText("People who can create dashboards add them here."),
  ).toBeVisible()
  await expect(page.getByRole("button", { name: "New dashboard" })).toHaveCount(0)
  expect(errors).toEqual([])
})

test("version history previews a revision and restores after a conflict reload", async ({ page }) => {
  const { dashboards, errors } = await setup(page)
  dashboards[0].revision = 3
  const bodies: unknown[] = []
  await page.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname
    const snapshot = (revision: number) => ({
      revision,
      name: "Plant overview",
      widget_count: revision === 1 ? 1 : 2,
      updated_by_name: "Dashboard operator",
      created_at: "2026-09-01T00:00:00Z",
    })
    if (path.endsWith("/dashboards/first/revisions"))
      return route.fulfill({ json: { data: [3, 2, 1].map(snapshot) } })
    if (path.endsWith("/dashboards/first/revisions/1"))
      return route.fulfill({
        json: {
          data: {
            ...snapshot(1),
            widgets: [dashboards[0].widgets[0]],
            layouts: {},
            defaults: dashboards[0].defaults,
            tags: [],
            folder: null,
          },
        },
      })
    if (path.endsWith("/dashboards/first/revisions/1/restore")) {
      bodies.push(route.request().postDataJSON())
      if (bodies.length === 1) {
        dashboards[0].revision = 4
        return route.fulfill({ status: 409, json: { message: "Changed in another session." } })
      }
      dashboards[0] = { ...dashboards[0], widgets: [dashboards[0].widgets[0]], revision: 5 }
      return route.fulfill({ json: { data: dashboards[0] } })
    }
    return route.fallback()
  })
  await page.goto(basePath + "/first")
  const open = async () => {
    await page.getByRole("button", { name: "More dashboard actions" }).click()
    await page.getByRole("menuitem", { name: "Version history" }).click()
  }
  const sheet = page.getByRole("dialog", { name: "Version history" })
  const restore = async () => {
    await sheet.getByRole("button", { name: "Restore version 1" }).click()
    await page.getByRole("alertdialog").getByRole("button", { name: "Restore version" }).click()
  }
  await open()
  await expect(sheet.getByRole("button", { name: /^v3/ })).toContainText("Current")
  await expect(sheet.getByRole("button", { name: "Restore version 3" })).toHaveCount(0)
  await sheet.getByRole("button", { name: /^v1/ }).click()
  await expect(sheet.getByRole("list", { name: "Panels in version 1" })).toContainText(
    "Current temperature",
  )
  await restore()
  await expect(sheet.getByText("This dashboard changed since you opened it.")).toBeVisible()
  await sheet.getByRole("button", { name: "Reload dashboard" }).click()
  await expect(sheet).toHaveCount(0)
  await open()
  await restore()
  await expect(sheet).toHaveCount(0)
  await expect.poll(() => bodies).toEqual([{ revision: 3 }, { revision: 4 }])
  expect(errors).toEqual([])
})


test("GPS map loads its worker, colours membership, and queries selectable dashed trails", async ({ page }, info) => {
  const { dashboards, errors } = await setup(page)
  const ids = [deviceId, "11111111-1111-4111-8111-111111111112", "11111111-1111-4111-8111-111111111113"]
  dashboards[0].widgets = [{ id: "gps", schema_version: 2, type: "location", title: "GPS monitoring", description: "", config: {
    sources: [], location_device_uuids: ids, geofence_uuid: "fence", show_trails: true, trail_window: "24h"
  } }]
  dashboards[0].layouts = { lg: [{ i: "gps", x: 0, y: 0, w: 12, h: 28 }] }
  const requests: { trail_window: string; include_trails: boolean }[] = []
  await page.route("**/location-map/query", route => {
    const input = route.request().postDataJSON()
    requests.push(input)
    return route.fulfill({ json: { data: {
      schema_version: "location-map.v1", trail_window: input.trail_window,
      geofence: { uuid: "fence", name: "Demo boundary", revision: 1, geometry: { type: "Polygon", coordinates: [[[-114.01,50.99],[-113.99,50.99],[-113.99,51.01],[-114.01,51.01],[-114.01,50.99]]] } },
      devices: ids.map((id, index) => ({ device_uuid: id, device_name: `Tracker ${index + 1}`, binding_uuid: id,
        condition: ["inside", "outside", "unknown"][index], wandering: false, active_alert: null, deployment_status: "applied",
        latest: { point: { longitude: -114 + index * 0.012, latitude: 51, accuracy_metres: 5 }, live_eligible: index < 2,
          received_at: new Date().toISOString(), observed_at: new Date().toISOString(), reason: index < 2 ? "eligible" : "stale" },
        trail: { sampled: false, segments: input.include_trails ? [[{ point: { longitude: -114, latitude: 50.996 } }, { point: { longitude: -114 + index * 0.012, latitude: 51 } }]] : [] }
      }))
    } } })
  })
  const workerResponse = page.waitForResponse(response => /maplibre-gl-worker.*\.js/.test(response.url()))
  await page.goto(basePath + "/first")
  expect((await workerResponse).ok()).toBe(true)
  // Markers take the theme's status colours, the same as the counts above the map.
  const rgbOf = (token: string) => page.evaluate((token) => {
    const probe = document.createElement("span")
    probe.style.color = `var(${token})`
    document.body.append(probe)
    const context = document.createElement("canvas").getContext("2d", { willReadFrequently: true })!
    context.fillStyle = getComputedStyle(probe).color
    context.fillRect(0, 0, 1, 1)
    const [r, g, b] = context.getImageData(0, 0, 1, 1).data
    probe.remove()
    return `rgb(${r}, ${g}, ${b})`
  }, token)
  await expect(page.getByRole("button", { name: "Tracker 1: inside", exact: true })).toHaveCSS("background-color", await rgbOf("--success"))
  await expect(page.getByRole("button", { name: "Tracker 2: outside", exact: true })).toHaveCSS("background-color", await rgbOf("--destructive"))
  await expect(page.getByRole("button", { name: "Tracker 3: unknown", exact: true })).toHaveCSS("background-color", await rgbOf("--muted-foreground"))
  const counts = page.getByRole("list", { name: "Devices by geofence state" })
  await expect(counts).toContainText("1 inside")
  await expect(counts).toContainText("1 outside")
  await expect(counts).toContainText("1 stale")
  await expect(counts).toContainText("None wandering or unknown")
  // The whole panel is map until a device is chosen; its details open in a card.
  const card = page.getByRole("region", { name: "Tracker 1 details", exact: true })
  await expect(card).toHaveCount(0)
  await page.getByRole("button", { name: "Tracker 1: inside", exact: true }).click()
  await expect(card).toContainText("Inside")
  await card.getByRole("button", { name: "All details" }).click()
  await expect(card).toContainText("Inside Demo boundary")
  await expect(card).toContainText("Geofence applied")
  await page.screenshot({ path: info.outputPath("gps-card-desktop.png") })
  await card.getByRole("button", { name: "Close details" }).click()
  await expect(card).toHaveCount(0)
  await expect(page.getByText("OpenStreetMap contributors")).toBeVisible()
  await page.getByRole("radio", { name: "Last 1h of movement", exact: true }).click()
  await expect.poll(() => requests.at(-1)?.trail_window).toBe("1h")
  await page.getByRole("switch", { name: "Movement trails", exact: true }).click()
  await expect.poll(() => requests.at(-1)?.include_trails).toBe(false)
  await page.getByRole("switch", { name: "Movement trails", exact: true }).click()
  await expect(page.getByRole("switch", { name: "Movement trails", exact: true })).toBeChecked()
  await expect(page.getByRole("region", { name: "GPS monitoring map", exact: true }).getByText("Off", { exact: true })).toHaveCount(0)
  await page.screenshot({ path: info.outputPath("gps-trails-desktop.png") })
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(page.getByRole("switch", { name: "Movement trails", exact: true })).toBeVisible()
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true)
  await page.screenshot({ path: info.outputPath("gps-trails-mobile.png"), fullPage: true })
  expect(errors).toEqual([])
})

test("GPS map keeps the person's zoom when new positions arrive", async ({ page }) => {
  const { dashboards, errors } = await setup(page)
  const ids = [deviceId, "11111111-1111-4111-8111-111111111112"]
  dashboards[0].widgets = [{ id: "gps", schema_version: 2, type: "location", title: "GPS monitoring", description: "", config: {
    sources: [], location_device_uuids: ids, show_trails: false, trail_window: "24h"
  } }]
  dashboards[0].layouts = { lg: [{ i: "gps", x: 0, y: 0, w: 12, h: 28 }] }
  let reads = 0
  await page.route("**/location-map/query", route => {
    reads++
    return route.fulfill({ json: { data: {
      schema_version: "location-map.v1", trail_window: "24h", geofence: null,
      devices: ids.map((id, index) => ({ device_uuid: id, device_name: `Tracker ${index + 1}`, binding_uuid: id,
        condition: "unknown", wandering: false, active_alert: null, deployment_status: null,
        // The second one has moved a little each time it is read.
        latest: { point: { longitude: -114 + index * (0.012 + reads * 0.0001), latitude: 51, accuracy_metres: 5 }, live_eligible: true,
          received_at: new Date().toISOString(), observed_at: new Date().toISOString(), reason: "eligible" },
        trail: { sampled: false, segments: [] } })),
    } } })
  })
  await page.goto(basePath + "/first")
  const marker = (index: number) => page.getByRole("button", { name: `Tracker ${index}: unknown`, exact: true })
  const apart = async () => {
    const [first, second] = [await marker(1).boundingBox(), await marker(2).boundingBox()]
    return Math.round(second!.x - first!.x)
  }
  await expect(marker(2)).toBeVisible()
  const fitted = await apart()
  // One level out halves the distance on screen.
  await page.getByRole("button", { name: "Zoom out" }).click()
  await expect.poll(async () => Math.abs((await apart()) - fitted / 2)).toBeLessThan(5)

  // Turning the trails on reads the positions again.
  await page.getByRole("switch", { name: "Movement trails", exact: true }).click()
  await expect.poll(() => reads).toBe(2)
  await page.waitForTimeout(500)
  expect(Math.abs((await apart()) - fitted / 2)).toBeLessThan(15)
  expect(errors).toEqual([])
})

test("GPS map stays when one refresh of it fails, and says it was not refreshed", async ({ page }) => {
  const { dashboards, errors } = await setup(page)
  dashboards[0].widgets = [{ id: "gps", schema_version: 2, type: "location", title: "GPS monitoring", description: "", config: {
    sources: [], location_device_uuids: [deviceId], show_trails: false, trail_window: "24h"
  } }]
  dashboards[0].layouts = { lg: [{ i: "gps", x: 0, y: 0, w: 12, h: 28 }] }
  let failing = false
  let failed = 0
  await page.route("**/location-map/query", route => {
    if (failing) {
      failed++
      return route.fulfill({ status: 500, json: { message: "Server Error" } })
    }
    return route.fulfill({ json: { data: {
      schema_version: "location-map.v1", trail_window: "24h", geofence: null,
      devices: [{ device_uuid: deviceId, device_name: "Tracker", binding_uuid: deviceId,
        condition: "unknown", wandering: false, active_alert: null, deployment_status: null,
        latest: { point: { longitude: -114, latitude: 51, accuracy_metres: 5 }, live_eligible: true,
          received_at: new Date().toISOString(), observed_at: new Date().toISOString(), reason: "eligible" },
        trail: { sampled: false, segments: [] } }],
    } } })
  })
  await page.goto(basePath + "/first?refresh=5")
  const map = page.getByRole("region", { name: "GPS monitoring map", exact: true })
  const marker = page.getByRole("button", { name: "Tracker: unknown", exact: true })
  await expect(marker).toBeVisible()
  await expect(map.getByText("Live", { exact: true })).toBeVisible()
  failing = true
  await expect.poll(() => failed, { timeout: 15000 }).toBeGreaterThan(0)
  // Long enough for the page to have shown the failure.
  await page.waitForTimeout(500)
  await expect(marker).toBeVisible()
  // Positions that were not read again are not called live.
  await expect(map.getByText("Not refreshed", { exact: true })).toBeVisible()
  await expect(map.getByText("Live", { exact: true })).toHaveCount(0)
  failing = false
  await map.getByRole("button", { name: "Retry map" }).click()
  await expect(map.getByText("Live", { exact: true })).toBeVisible()
  await expect(map.getByRole("button", { name: "Retry map" })).toHaveCount(0)

  // With nothing read yet there is no map to keep.
  failing = true
  await page.reload()
  await expect(page.getByRole("button", { name: "Retry map" })).toBeVisible({ timeout: 15000 })
  await expect(map).toHaveCount(0)
  expect(errors).toEqual([])
})

/** A dashboard of one GPS map, whose positions are read or refused as `answer` says of the period asked for. */
async function gpsMap(page: Page, answer: { refuse?: (window: string) => { status: number; message: string } | undefined }) {
  const { dashboards, errors } = await setup(page)
  dashboards[0].widgets = [{ id: "gps", schema_version: 2, type: "location", title: "GPS monitoring", description: "", config: {
    sources: [], location_device_uuids: [deviceId], show_trails: true, trail_window: "24h"
  } }]
  dashboards[0].layouts = { lg: [{ i: "gps", x: 0, y: 0, w: 12, h: 28 }] }
  await page.route("**/location-map/query", route => {
    const window = route.request().postDataJSON().trail_window as string
    const refused = answer.refuse?.(window)
    if (refused) return route.fulfill({ status: refused.status, json: { message: refused.message } })
    const count = window === "24h" ? 2 : 5
    return route.fulfill({ json: { data: {
      schema_version: "location-map.v1", trail_window: window, geofence: null,
      devices: [{ device_uuid: deviceId, device_name: "Tracker", binding_uuid: deviceId,
        condition: "unknown", wandering: false, active_alert: null, deployment_status: null,
        latest: { point: { longitude: -114, latitude: 51, accuracy_metres: 5 }, live_eligible: true,
          received_at: new Date().toISOString(), observed_at: new Date().toISOString(), reason: "eligible" },
        trail: { sampled: false, segments: [Array.from({ length: count }, (_, index) => ({ point: { longitude: -114 - index * 0.001, latitude: 51 } }))] } }],
    } } })
  })
  return { errors, map: page.getByRole("region", { name: "GPS monitoring map", exact: true }), marker: page.getByRole("button", { name: "Tracker: unknown", exact: true }) }
}

test("GPS map and its periods stay when another period cannot be read", async ({ page }) => {
  let failing = true
  const { errors, map, marker } = await gpsMap(page, { refuse: (window) => (failing && window === "7d" ? { status: 500, message: "Server Error" } : undefined) })
  await page.goto(basePath + "/first")
  await expect(marker).toBeVisible()
  await map.getByRole("radio", { name: "Last 7d of movement" }).click()
  await expect(map.getByText("Not refreshed", { exact: true })).toBeVisible()
  await expect(marker).toBeVisible()
  // The trail in view is still that of the period read last, and says so.
  await marker.click()
  await map.getByRole("button", { name: "All details" }).click()
  await expect(map.getByText("24h · 2 points")).toBeVisible()
  // Back to the period that was read, and from there to the other again.
  await map.getByRole("radio", { name: "Last 24h of movement" }).click()
  await expect(map.getByText("Live", { exact: true })).toBeVisible()
  await map.getByRole("radio", { name: "Last 7d of movement" }).click()
  await expect(map.getByText("Not refreshed", { exact: true })).toBeVisible()
  failing = false
  await map.getByRole("button", { name: "Retry map" }).click()
  await expect(map.getByText("7d · 5 points")).toBeVisible()
  await expect(map.getByText("Live", { exact: true })).toBeVisible()
  expect(errors).toEqual([])
})

for (const [status, message, shown] of [
  [403, "This action is unauthorized.", "You do not have permission for this action in this organization."],
  [404, "One of these devices is not in this organization.", "One of these devices is not in this organization."],
] as const) {
  test(`GPS map goes, and says why, once its positions answer ${status}`, async ({ page }) => {
    let refused: { status: number; message: string } | undefined
    const { errors, map, marker } = await gpsMap(page, { refuse: () => refused })
    await page.goto(basePath + "/first?refresh=5")
    await expect(marker).toBeVisible()
    refused = { status, message }
    await expect(page.getByText(shown)).toBeVisible({ timeout: 15000 })
    await expect(marker).toHaveCount(0)
    await expect(map).toHaveCount(0)
    // An outage after it does not bring the old positions back.
    refused = { status: 500, message: "The positions could not be read." }
    await expect(page.getByText("The positions could not be read.")).toBeVisible({ timeout: 15000 })
    await expect(marker).toHaveCount(0)
    refused = undefined
    await page.getByRole("button", { name: "Retry map" }).click()
    await expect(marker).toBeVisible()
    expect(errors).toEqual([])
  })
}

test("GPS map stays where the arrow keys moved it when new positions arrive", async ({ page }) => {
  const { dashboards, errors } = await setup(page)
  dashboards[0].widgets = [{ id: "gps", schema_version: 2, type: "location", title: "GPS monitoring", description: "", config: {
    sources: [], location_device_uuids: [deviceId], show_trails: false, trail_window: "24h"
  } }]
  dashboards[0].layouts = { lg: [{ i: "gps", x: 0, y: 0, w: 12, h: 28 }] }
  let reads = 0
  await page.route("**/location-map/query", route => {
    reads++
    return route.fulfill({ json: { data: {
      schema_version: "location-map.v1", trail_window: "24h", geofence: null,
      devices: [{ device_uuid: deviceId, device_name: "Tracker", binding_uuid: deviceId,
        condition: "unknown", wandering: false, active_alert: null, deployment_status: null,
        latest: { point: { longitude: -114 + reads * 0.00001, latitude: 51, accuracy_metres: 5 }, live_eligible: true,
          received_at: new Date().toISOString(), observed_at: new Date().toISOString(), reason: "eligible" },
        trail: { sampled: false, segments: [] } }],
    } } })
  })
  await page.goto(basePath + "/first")
  const marker = page.getByRole("button", { name: "Tracker: unknown", exact: true })
  await expect(marker).toBeVisible()
  const left = async () => (await marker.boundingBox())!.x
  const fitted = await left()
  await page.locator(".maplibregl-canvas").focus()
  await page.keyboard.press("ArrowRight")
  await expect.poll(async () => fitted - (await left())).toBeGreaterThan(80)
  await page.waitForTimeout(500)
  const panned = await left()

  // Turning the trails on reads the positions again.
  await page.getByRole("switch", { name: "Movement trails", exact: true }).click()
  await expect.poll(() => reads).toBe(2)
  await page.waitForTimeout(500)
  expect(Math.abs((await left()) - panned)).toBeLessThan(10)
  expect(errors).toEqual([])
})

test("Dashboards in the sidebar always opens the library", async ({ page }) => {
  const { dashboards } = await library(page)
  const sidebar = page.getByRole("navigation", { name: "Workspace" })
  const dashboardsLink = sidebar.getByRole("link", { name: "Dashboards", exact: true })
  const plant = `${basePath}/${dashboards[0].uuid}`
  await page.goto(basePath)
  await page.getByRole("link", { name: "Plant overview", exact: true }).click()
  await expect(page).toHaveURL(plant)

  // From the dashboard itself.
  await dashboardsLink.click()
  await expect(page).toHaveURL(basePath)
  await expect(page.getByRole("link", { name: "Plant overview", exact: true })).toBeVisible()

  // And from another page, after a dashboard was the last thing open.
  await page.goto(plant)
  await expect(page.getByRole("heading", { level: 1 })).toContainText("Plant overview")
  await sidebar.getByRole("link", { name: "Devices", exact: true }).click()
  await expect(page).toHaveURL(`/organizations/${org}/devices`)
  await dashboardsLink.click()
  await expect(page).toHaveURL(basePath)
})

test("a copied dashboard link opens on the billing account's main address", async ({ page, context }) => {
  // Spec 036 FR-033: copied on the platform's address, the link still carries the account's own.
  await context.grantPermissions(["clipboard-read", "clipboard-write"])
  await setup(page)
  await page.route("**/organizations/*/context", (route) =>
    route.fulfill({ json: { data: { uuid: org, name: "Acme Manufacturing", slug: "acme", portal_url: "https://portal.example.org", capabilities: { devices: { manage: true, view: true } } } } }),
  )
  // Until the organization's context has loaded, a copied link carries the page's own address.
  const loaded = page.waitForResponse("**/organizations/*/context")
  await page.goto(basePath + "/first")
  await (await loaded).finished()
  await page.getByRole("button", { name: "Copy link", exact: true }).click()
  await expect(page.getByText("Dashboard link copied")).toBeVisible()
  const copied = new URL(await page.evaluate(() => navigator.clipboard.readText()))
  expect(copied.origin).toBe("https://portal.example.org")
  expect(copied.pathname).toBe(basePath + "/first")
})


test("a panel links to other dashboards, found by name or place, and its footer leads there", async ({ page }, info) => {
  const { calls, dashboards, errors } = await setup(page)
  const line = "99999999-9999-4999-8999-999999999991", hidden = "99999999-9999-4999-8999-999999999992"
  dashboards.push(
    { ...structuredClone(dashboards[1]!), uuid: line, name: "Line speeds" },
    { ...structuredClone(dashboards[1]!), uuid: "99999999-9999-4999-8999-999999999993", name: "Water" },
  )
  // The other panel already leads to one this person cannot open: it stays, and is not named.
  dashboards[0]!.widgets[1]!.config.dashboard_links = [hidden, "second"]
  await page.route("**/dashboard-places", (route) =>
    route.fulfill({ json: { data: [{ dashboard_uuid: line, uuid: "place", name: "North hall", path: "RiversidePlant/NorthHall" }] } }))
  await page.goto(basePath + "/first")
  const history = page.locator("#panel-chart")
  await expect(history.getByRole("navigation", { name: "Linked dashboards" }).getByRole("link")).toHaveText(["Utilities"])

  // Reading the dashboard is enough to start: choosing links opens its draft.
  await menu(page)
  await page.getByRole("menuitem", { name: "Link dashboards…" }).click()
  const dialog = page.getByRole("dialog", { name: "Link dashboards to Current temperature" })
  await dialog.getByRole("combobox", { name: "Dashboards" }).click()
  const options = page.getByRole("listbox", { name: "Dashboards" }).getByRole("option")
  await expect(options).toHaveCount(3)
  await page.screenshot({ path: info.outputPath("picker.png") })
  await page.getByPlaceholder(/^Search/).last().fill("riverside plant")
  await expect(options).toHaveCount(1)
  await options.filter({ hasText: "Line speeds" }).click()
  await page.getByPlaceholder(/^Search/).last().fill("util")
  await options.filter({ hasText: "Utilities" }).click()
  await page.getByPlaceholder(/^Search/).last().fill("water")
  await options.filter({ hasText: "Water" }).click()
  await page.getByPlaceholder(/^Search/).last().fill("")
  await page.screenshot({ path: info.outputPath("picked.png") })
  await page.keyboard.press("Escape")
  await expect(dialog.getByRole("combobox", { name: "Dashboards" })).toContainText("Line speeds, Utilities, Water")
  await expect(page.getByRole("listbox", { name: "Dashboards" })).toHaveCount(0)
  const results = await new AxeBuilder({ page }).include('[role="dialog"]').analyze()
  expect(results.violations).toEqual([])
  await dialog.getByRole("button", { name: "Apply to dashboard" }).click()
  await expect(page.getByText("Unsaved changes", { exact: true })).toBeVisible()
  expect(calls.writes).toBe(0)
  await page.getByRole("button", { name: "Save dashboard", exact: true }).click()
  await expect.poll(() => calls.writes).toBe(1)
  expect(dashboards[0]!.widgets[0]!.config.dashboard_links).toEqual([line, "second", "99999999-9999-4999-8999-999999999993"])
  expect(dashboards[0]!.widgets[1]!.config.dashboard_links).toEqual([hidden, "second"])

  // One footer, with the names at its right end and those that do not fit in a menu.
  const card = page.locator("#panel-status")
  const links = card.getByRole("navigation", { name: "Linked dashboards" })
  await expect(card.locator('[data-slot="widget-footer"]')).toHaveCount(1)
  await expect(links.getByRole("link")).toHaveText(["Line speeds", "Utilities"])
  const edges = await Promise.all([links, card].map(async (one) => { const box = (await one.boundingBox())!; return box.x + box.width }))
  expect(edges[1]! - edges[0]!).toBeLessThan(24)
  await page.screenshot({ path: info.outputPath("linked.png") })
  await links.getByRole("button", { name: "1 more" }).click()
  await expect(page.getByRole("menuitem", { name: "Water" })).toBeVisible()
  await page.keyboard.press("Escape")
  await links.getByRole("link", { name: "Line speeds" }).click()
  await expect(page).toHaveURL(`${basePath}/${line}`)
  await expect(page.getByRole("heading", { level: 1, name: "Line speeds" })).toBeVisible()
  expect(errors).toEqual([])
})

test("links are kept in the panel editor when the panel becomes another kind", async ({ page }) => {
  const { calls, dashboards, errors } = await setup(page)
  dashboards[0]!.widgets[0]!.config.dashboard_links = ["second"]
  await page.goto(basePath + "/first?edit-panel=status")
  const links = page.getByRole("combobox", { name: "Dashboards" })
  await expect(links).toContainText("Utilities")
  await page.getByRole("combobox", { name: "Visualization: Status" }).click()
  await page.getByRole("option", { name: /Gauge/ }).first().click()
  await expect(page.getByRole("combobox", { name: "Visualization: Gauge" })).toBeVisible()
  await expect(links).toContainText("Utilities")
  await page.getByRole("button", { name: "Apply to dashboard" }).click()
  await page.getByRole("button", { name: "Save dashboard", exact: true }).click()
  await expect.poll(() => calls.writes).toBe(1)
  expect(dashboards[0]!.widgets[0]).toMatchObject({ type: "gauge", config: { dashboard_links: ["second"] } })
  expect(errors).toEqual([])
})
