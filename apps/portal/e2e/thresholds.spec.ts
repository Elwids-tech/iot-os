import AxeBuilder from "@axe-core/playwright"
import { test, expect, type Page } from "@playwright/test"
import { mockBranding } from "./branding-mock"

/** Thresholds (spec 048 stories 1 and 6), against a mocked API: set on the profile, followed by panels. */
const org = "a0000000-0000-4000-8000-000000000001"
const profile = "b0000000-0000-4000-8000-000000000001"
const temperature = "c0000000-0000-4000-8000-000000000001"
const device = "d0000000-0000-4000-8000-000000000001"

type Saved = Record<string, unknown> & { definition: { ranges: unknown[] } }

async function setup(page: Page, options: { manage?: boolean; reading?: "bare" | "alerting"; onOff?: boolean } = {}) {
  const errors: string[] = []
  page.on("pageerror", (error) => errors.push(error.message))
  const saves: Saved[] = []
  let sets: Record<string, unknown>[] = []
  const organization = {
    uuid: org,
    name: "Example Cold Store",
    slug: "example-cold-store",
    capabilities: {
      manage_administration: false,
      devices: { view: true, manage: true },
      thresholds: { manage: options.manage ?? true },
      device_profiles: { view_any: true, view: true, create: true, update: true, delete_draft: true, validate: false, publish: true },
      dashboards: { view: true, create: true, manage: true },
    },
  }
  const reading = {
    uuid: temperature,
    key: "temperature",
    label: "Air temperature",
    kind: "measurement",
    data_type: "number",
    unit: "°C",
    format: null,
    reports_state: false,
    accepts_command: false,
    validation_logic: null,
    display_config: null,
    reporting_config: null,
    counter_config: null,
    description: null,
    parameter_group_uuid: null,
    sort_order: 1,
    published: true,
    ...(options.onOff ? { data_type: "boolean", unit: null } : {}),
  }
  const detail = {
    uuid: profile,
    code: "cold-room",
    name: "Cold room sensors",
    category: null,
    description: null,
    extensions: {},
    status: "published",
    revision: 1,
    draft_revision: 1,
    updated_at: "2026-09-01T00:00:00Z",
    devices_count: 4,
    parameter_groups: [],
    parameters: [reading],
    active_artifact: null,
  }
  const source = (extra: Record<string, unknown>) => ({
    device_uuid: device,
    parameter_uuid: temperature,
    device_name: "cold-room-1",
    label: "Air temperature",
    unit: "°C",
    data_type: "number",
    precision: 1,
    color: "#2563eb",
    base: { label: "Current", color: "#64748b" },
    thresholds: [],
    ...extra,
  })
  const panel = (id: string, title: string, extra: Record<string, unknown>) => ({
    id,
    type: "status",
    title,
    description: "",
    schema_version: 2,
    config: { sources: [source(extra)] },
  })
  const dashboard = {
    uuid: "first",
    name: "Cold storage",
    widgets: [
      panel("following", "Follows the reading", { follow_thresholds: true }),
      panel("own", "Own ranges", { thresholds: [{ value: 3, label: "Mine", color: "#844600" }] }),
    ],
    layouts: { lg: [{ i: "following", x: 0, y: 0, w: 6, h: 12 }, { i: "own", x: 6, y: 0, w: 6, h: 12 }] },
    defaults: { range: { mode: "relative", preset: "6h" }, timezone: "utc", refresh: 0 },
    revision: 1,
    tags: [],
    folder: null,
    starred: false,
    last_viewed_at: null,
    created_by: 7,
    created_by_name: "Ada Operator",
    updated_by_name: null,
    created_at: "2026-09-01T00:00:00Z",
    updated_at: "2026-09-01T00:00:00Z",
  }
  const definition = {
    ranges: [
      { key: "r1", from: null, label: "Normal", level: "normal", alert: false },
      { key: "r2", from: 5, label: "Warm", level: "warning", alert: false },
    ],
  }
  const storedSet = (stored: unknown, revision: number) => ({
    uuid: "e0000000-0000-4000-8000-000000000001",
    profile_uuid: profile,
    parameter_uuid: temperature,
    parameter_key: "temperature",
    parameter_label: "Air temperature",
    device_uuid: null,
    kind: "numeric",
    unit: "°C",
    unit_changed: false,
    parameter_removed: false,
    definition: stored,
    recipients: [],
    notify_on_clear: true,
    revision,
    updated_at: "2026-09-01T00:00:00Z",
    updated_by: null,
  })
  if (options.reading === "alerting")
    sets = [storedSet({ ranges: [definition.ranges[0], { ...definition.ranges[1], alert: true }] }, 1)]
  let saved: unknown
  await page.route("**/api/**", async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname
    const json = (data: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) })
    const base = `/api/v1/organizations/${org}`
    if (path === "/api/v1/me")
      return json({ data: { id: 7, name: "Ada Operator", email: "ada@example.test", email_verified_at: "2026-01-01", capabilities: { platform_administration: false }, organizations: [organization] } })
    if (path === `${base}/context`) return json({ data: organization })
    if (path === `${base}/device-profiles/${profile}`) return json({ data: detail })
    if (path === `${base}/device-profiles`) return json({ data: [detail], meta: { current_page: 1, last_page: 1, total: 1 } })
    if (path === `${base}/thresholds` && request.method() === "PUT") {
      const body = request.postDataJSON() as Saved
      saves.push(body)
      saved = body.definition
      const stored = storedSet(body.definition, 1)
      sets = [stored]
      return json({ data: stored })
    }
    if (path === `${base}/thresholds`) return json({ data: sets })
    if (path === `${base}/thresholds/effective`)
      return json({
        data: [
          {
            device_uuid: device,
            // A bare reading has nothing until something is saved.
            thresholds:
              options.reading === "bare" && !saved
                ? []
                : [{ parameter_uuid: temperature, parameter_key: "temperature", parameter_label: "Air temperature", set_uuid: "s1", source: "profile", kind: "numeric", unit: "°C", unit_changed: false, definition: saved ?? definition }],
          },
        ],
      })
    if (path === `${base}/dashboards`) return json({ data: [dashboard] })
    if (path === `${base}/dashboards/first`) return json({ data: dashboard })
    if (path === `${base}/devices/${device}`)
      return json({
        data: {
          uuid: device,
          name: "cold-room-1",
          lifecycle: "active",
          applied_configuration_uuid: "applied",
          last_applied_configuration_uuid: "applied",
          configurations: [
            {
              uuid: "applied",
              profile_uuid: profile,
              definition: { profile_canonical_json: JSON.stringify({ profile: { uuid: profile, name: "Cold room sensors" }, parameters: [reading] }) },
            },
          ],
        },
      })
    if (path === `${base}/devices`) return json({ data: [{ uuid: device, name: "cold-room-1" }], meta: { current_page: 1, last_page: 1, total: 1 } })
    if (path.endsWith("/measurements/latest"))
      return json({
        data: [
          { parameter_uuid: temperature, key: "temperature", label: "Air temperature", data_type: "number", unit: "°C", value: 6.2, quality: "good", received_at: new Date().toISOString(), observed_at: new Date().toISOString(), last_valid_received_at: new Date().toISOString(), diagnostic: null, historical: false },
        ],
        presence: "online",
      })
    if (path.endsWith("/measurements/history")) return json({ data: [] })
    return json({ data: [] })
  })
  await mockBranding(page)
  return { errors, saves }
}

async function accessible(page: Page) {
  // Colour fades would read as low contrast while they run.
  await page.evaluate(() =>
    Promise.all(
      document
        .getAnimations()
        .filter((animation) => animation.effect?.getComputedTiming().iterations !== Infinity)
        .map((animation) => animation.finished.catch(() => {})),
    ),
  )
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])
}

test("sets a reading's thresholds on its profile, low limits included", async ({ page }) => {
  const { errors, saves } = await setup(page)
  await page.goto(`/organizations/${org}/device-profiles/${profile}/thresholds`)

  await expect(page.getByRole("tab", { name: "Thresholds" })).toHaveAttribute("aria-selected", "true")
  await page.getByRole("button", { name: "Add threshold" }).click()
  await expect(page.getByRole("spinbutton", { name: "Threshold 1: from" })).toBeFocused()
  await page.getByRole("spinbutton", { name: "Threshold 1: from" }).fill("5")
  await page.getByRole("textbox", { name: "Threshold 1: name" }).fill("Warm")
  await page.getByRole("button", { name: "Threshold 1: colour" }).click()
  await page.getByRole("textbox", { name: "Hex colour" }).fill("#2e90fa")
  await page.getByRole("textbox", { name: "Hex colour" }).press("Enter")

  // A low limit is a row below the others, and Base takes the colour of what is under it.
  await page.getByRole("button", { name: "Base: colour" }).click()
  // Named by picker: the one just closed is still fading out.
  await page.getByRole("dialog", { name: "Base: colour" }).getByRole("button", { name: "Critical" }).click()
  await page.getByRole("textbox", { name: "Base: name" }).fill("Freezing")
  await page.getByRole("button", { name: "Add threshold" }).click()
  await page.getByRole("spinbutton", { name: "Threshold 2: from" }).fill("-20")
  await page.getByRole("button", { name: "Threshold 2: colour" }).click()
  await page.getByRole("dialog", { name: "Threshold 2: colour" }).getByRole("button", { name: "Normal" }).click()
  await page.getByRole("textbox", { name: "Threshold 2: name" }).click()

  // Once the row is left, the list reads from the highest down.
  await page.getByRole("textbox", { name: "Base: name" }).click()
  await expect(page.getByRole("spinbutton", { name: "Threshold 1: from" })).toHaveValue("-20")
  await expect(page.getByRole("spinbutton", { name: /: from$/ }).first()).toHaveValue("5")
  await expect(page.getByRole("combobox")).toHaveCount(0)
  await accessible(page)
  await page.getByRole("button", { name: "Save thresholds" }).click()

  await expect.poll(() => saves.length).toBe(1)
  expect(saves[0]).toMatchObject({
    profile,
    parameter: temperature,
    revision: 0,
    definition: {
      ranges: [
        { from: null, label: "Freezing", level: "critical", alert: false },
        { from: -20, label: "Normal", level: "normal", alert: false },
        { from: 5, label: "Warm", level: "normal", color: "#2e90fa", alert: false },
      ],
    },
  })
  // The saved set is read back, so there is nothing left to save.
  await expect(page.getByRole("button", { name: "Save thresholds" })).toBeDisabled()
  expect(errors).toEqual([])
})

test("shows the ranges without letting them be changed", async ({ page }) => {
  await setup(page, { manage: false })
  await page.goto(`/organizations/${org}/device-profiles/${profile}/thresholds`)

  await expect(page.getByText("You can see these thresholds but not change them.")).toBeVisible()
  await expect(page.getByRole("button", { name: "Save thresholds" })).toHaveCount(0)
})

test("a following panel shows the reading's ranges and another keeps its own", async ({ page }) => {
  const { errors } = await setup(page)
  await page.goto(`/organizations/${org}/dashboards/first`)

  // "Warm" is the profile's range, on the following panel only; "Mine" is the other panel's own.
  await expect(page.getByText("Warm", { exact: true })).toHaveCount(1)
  await expect(page.getByText("Mine", { exact: true })).toHaveCount(1)
  await accessible(page)
  expect(errors).toEqual([])
})

test("the panel editor follows the reading and keeps only colours of its own", async ({ page }) => {
  const { errors } = await setup(page)
  await page.goto(`/organizations/${org}/dashboards/first?edit-panel=following`)

  await expect(page.getByRole("radio", { name: "From the reading" })).toBeChecked()
  await expect(page.getByText("5 °C and above")).toBeVisible()
  await page.getByRole("button", { name: "Colour of Warm on this panel" }).click()
  await page.getByRole("textbox", { name: "Hex colour" }).fill("#ff00ff")
  await page.getByRole("textbox", { name: "Hex colour" }).press("Enter")
  await expect(page.getByRole("button", { name: "Reset colours" })).toBeVisible()
  await accessible(page)

  await page.getByRole("radio", { name: "Own colours only" }).click()
  await expect(page.getByRole("button", { name: "Add threshold" })).toBeVisible()
  expect(errors).toEqual([])
})

test("edits the reading's thresholds without leaving the panel", async ({ page }) => {
  const { errors, saves } = await setup(page, { reading: "alerting" })
  await page.goto(`/organizations/${org}/dashboards/first?edit-panel=following`)

  await page.getByRole("button", { name: "Edit thresholds" }).click()
  const dialog = page.getByRole("dialog", { name: "Air temperature thresholds" })
  await expect(dialog.getByRole("columnheader", { name: "From" })).toBeVisible()
  await dialog.getByRole("spinbutton", { name: "Threshold 1: from" }).fill("6")
  await accessible(page)
  await dialog.getByRole("button", { name: "Save thresholds" }).click()

  await expect(dialog).toBeHidden()
  // What was already alerting still is: the editor keeps it.
  expect(saves[0]).toMatchObject({ profile, revision: 1, definition: { ranges: [{ from: null }, { key: "r2", from: 6, alert: true }] } })
  await expect(page.getByText("6 °C and above")).toBeVisible()
  expect(errors).toEqual([])
})

test("uses a panel's own ranges for the reading once the devices are chosen", async ({ page }) => {
  const { errors, saves } = await setup(page, { reading: "bare" })
  await page.goto(`/organizations/${org}/dashboards/first?edit-panel=own`)

  await page.getByRole("button", { name: "Use for this reading" }).click()
  const dialog = page.getByRole("dialog", { name: "Use these for Air temperature" })
  const confirm = dialog.getByRole("button", { name: "Use for this reading" })
  await expect(dialog.getByRole("radio", { checked: true })).toHaveCount(0)
  await expect(confirm).toBeDisabled()
  await dialog.getByRole("radio", { name: "All devices that use Cold room sensors" }).click()
  await dialog.getByRole("textbox", { name: "Name of 3 °C and above" }).fill("High")
  await accessible(page)
  await confirm.click()

  await expect(dialog).toBeHidden()
  expect(saves[0]).not.toHaveProperty("device")
  expect(saves[0]).toMatchObject({
    profile,
    parameter: temperature,
    revision: 0,
    definition: {
      ranges: [
        { from: null, label: "Current", level: "normal", color: "#64748b", alert: false },
        // The panel drew it in the warning preset's colour.
        { from: 3, label: "High", level: "warning", alert: false },
      ],
    },
  })
  await expect(page.getByRole("radio", { name: "From the reading" })).toBeChecked()
  await expect(page.getByText("3 °C and above")).toBeVisible()
  expect(errors).toEqual([])
})

test("says which alerts replacing the reading's thresholds would stop", async ({ page }) => {
  const { saves } = await setup(page, { reading: "alerting" })
  await page.goto(`/organizations/${org}/dashboards/first?edit-panel=own`)

  await expect(page.getByText("These differ from the reading’s thresholds", { exact: false })).toBeVisible()
  await page.getByRole("button", { name: "Replace the reading’s thresholds" }).click()
  const dialog = page.getByRole("dialog", { name: "Use these for Air temperature" })
  await dialog.getByRole("radio", { name: "Only cold-room-1" }).click()
  await expect(dialog.getByText("Alerting stops for", { exact: false })).toHaveCount(0)
  await dialog.getByRole("radio", { name: "All devices that use Cold room sensors" }).click()
  await expect(dialog.getByText("Alerting stops for Warm.", { exact: false })).toBeVisible()
  await dialog.getByRole("button", { name: "Cancel" }).click()
  expect(saves).toEqual([])
})

test("offers neither to someone who may not manage thresholds", async ({ page }) => {
  await setup(page, { manage: false })
  await page.goto(`/organizations/${org}/dashboards/first?edit-panel=own`)
  await expect(page.getByRole("radio", { name: "Own colours only" })).toBeChecked()
  await expect(page.getByRole("button", { name: /Use for this reading|Replace the reading/ })).toHaveCount(0)

  await page.goto(`/organizations/${org}/dashboards/first?edit-panel=following`)
  await expect(page.getByRole("radio", { name: "From the reading" })).toBeChecked()
  await expect(page.getByRole("button", { name: "Edit thresholds" })).toHaveCount(0)
})

test("names an on/off reading's states in a table", async ({ page }) => {
  const { errors, saves } = await setup(page, { onOff: true })
  await page.goto(`/organizations/${org}/device-profiles/${profile}/thresholds`)

  await expect(page.getByRole("columnheader", { name: "Device sends" })).toBeVisible()
  await page.getByRole("textbox", { name: "On: name" }).fill("Door open")
  await accessible(page)
  await page.getByRole("button", { name: "Save thresholds" }).click()

  await expect.poll(() => saves.length).toBe(1)
  expect(saves[0]).toMatchObject({ definition: { values: [{ value: "true", label: "Door open" }, { value: "false", label: "Off" }] } })
  expect(errors).toEqual([])
})
