import { test, expect, type Page } from "@playwright/test"
import AxeBuilder from "@axe-core/playwright"

const org = "08b842d4-dbe9-44b7-a82f-8409bf31401a"
const base = `/organizations/${org}`
const deviceId = "13131313-1313-4313-8313-131313131313"
const profileId = "55555555-5555-4555-8555-555555555555"
const artifactId = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
const configurationId = "44444444-4444-4444-8444-444444444444"
const ago = (seconds: number) => new Date(Date.now() - seconds * 1000).toISOString()

const parameter = (uuid: string, key: string, label: string, data_type: string, unit: string) => ({
  uuid,
  key,
  label,
  kind: "measurement",
  data_type,
  format: null,
  unit,
  reports_state: true,
  accepts_command: false,
  validation: null,
  display: null,
  reporting: null,
  counter: null,
  ingress_conversion: null,
})
const parameters = [
  parameter("a1a1a1a1-a1a1-4a1a-8a1a-a1a1a1a1a1a1", "pm2_5", "PM2.5", "number", "µg/m³"),
  parameter("a2a2a2a2-a2a2-4a2a-8a2a-a2a2a2a2a2a2", "pm10", "PM10", "number", "µg/m³"),
  parameter("a3a3a3a3-a3a3-4a3a-8a3a-a3a3a3a3a3a3", "co2", "CO2", "integer", "ppm"),
  parameter("a4a4a4a4-a4a4-4a4a-8a4a-a4a4a4a4a4a4", "temperature", "Temperature", "number", "°C"),
]
const profile = {
  uuid: profileId,
  code: "air-quality-sensor",
  name: "Air quality sensor",
  description: null,
  category: null,
  status: "published",
  revision: 1,
  draft_revision: 1,
  definition_hash: "hash",
  published_at: ago(86400),
  extensions: null,
  updated_at: ago(86400),
}
const artifact = {
  uuid: artifactId,
  profile_uuid: profileId,
  revision: 1,
  definition_hash: "hash",
  status: "active",
  compiled_at: ago(86400),
  definition: {
    schema_version: "device-profile.v2",
    profile: { uuid: profileId, code: profile.code, name: profile.name, category: null, revision: 1 },
    parameters,
    calculations: [],
    alarm_templates: [],
  },
}
const gateway = {
  uuid: "66666666-6666-4666-8666-666666666666",
  name: "Office gateway",
  edge_node_id: "office",
  connection_uuid: "88888888-8888-4888-8888-888888888888",
  group_id: "office-group",
  presence: "online",
  last_seen_at: ago(3),
  sources_count: 1,
}
const source = (metrics: Array<{ name: string; datatype: string; value: unknown }>) => ({
  uuid: "99999999-9999-4999-8999-999999999999",
  assigned_device_uuid: null,
  setup_device_uuid: deviceId,
  source_device_id: "air-1",
  status: "pending",
  presence: "online",
  session_id: null,
  birth_revision: 1,
  metrics,
  last_seen_at: ago(3),
  gateway,
})
// Temperature arrives as tenths in an Int16, so only its row offers a unit conversion.
const matching = [
  { name: "pm2_5", datatype: "Float", value: 12.5 },
  { name: "pm10", datatype: "Float", value: 20.1 },
  { name: "CO2", datatype: "UInt16", value: 640 },
  { name: "Temperature", datatype: "Int16", value: 215 },
]
const device = {
  uuid: deviceId,
  code: "air-1",
  name: "Office air",
  serial_number: null,
  description: null,
  lifecycle: "registered",
  presence: "unseen",
  deployment_status: "idle",
  draft_revision: 1,
  deployment_generation: 0,
  state_revision: 0,
  desired_configuration_uuid: null,
  applied_configuration_uuid: null,
  last_applied_configuration_uuid: null,
  diagnostic: null,
  last_seen_at: null,
  operation: null,
  candidate: null,
  profile: null,
  retention: { days: 90, source: "platform" },
  draft: null,
  draft_artifact: null,
  configurations: [],
}

type Call = { step: "save" | "validate" | "activate"; body: Record<string, any> }

async function setup(
  page: Page,
  {
    metrics = matching,
    problems,
    installed = false,
    start,
  }: {
    metrics?: typeof matching
    problems?: Record<string, string[]>
    installed?: boolean
    /** The device as it is when the page opens, instead of a new one. */
    start?: Record<string, any>
  } = {},
) {
  const state = { errors: [] as string[], calls: [] as Call[] }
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
  const discovered = source(metrics)
  let current: Record<string, any> = installed
    ? {
        ...device,
        installations: [
          { uuid: "c9c9c9c9-c9c9-4c9c-8c9c-c9c9c9c9c9c9", manufacturer_serial: "AIR-1", adapter_revision_uuid: null, started_at: ago(3600), ended_at: null },
        ],
      }
    : (start ?? device)
  await page.route("**/api/**", async (route) => {
    const request = route.request(),
      url = new URL(request.url()),
      path = url.pathname,
      method = request.method()
    const json = (data: unknown, status = 200) =>
      route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) })
    const page1 = (data: unknown[]) =>
      json({ data, meta: { current_page: 1, last_page: 1, total: data.length } })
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
    if (path.endsWith("/device-profiles")) return page1([profile])
    if (path.endsWith(`/device-profiles/${profileId}/artifacts`)) {
      const { definition: _definition, profile_uuid: _profile, ...summary } = artifact
      return page1([summary])
    }
    if (path.endsWith(`/device-profiles/${profileId}/artifacts/1`)) return json({ data: artifact })
    if (path.endsWith("/discovery-candidates")) return page1([discovered])
    if (path.endsWith(`/discovery-candidates/${discovered.uuid}`)) return json({ data: discovered })
    if (path.endsWith(`/devices/${deviceId}`)) return json({ data: current })
    if (path.endsWith(`/devices/${deviceId}/configuration`) && method === "PUT") {
      const { draft_revision, ...draft } = request.postDataJSON()
      state.calls.push({ step: "save", body: { draft_revision, ...draft } })
      if (draft_revision !== current.draft_revision) return json({ message: "Changed." }, 409)
      current = { ...current, draft, draft_artifact: artifact, draft_revision: draft_revision + 1 }
      return json({ data: current })
    }
    if (path.endsWith(`/devices/${deviceId}/validate`)) {
      const body = request.postDataJSON()
      state.calls.push({ step: "validate", body })
      if (body.draft_revision !== current.draft_revision) return json({ message: "Changed." }, 409)
      if (problems) return json({ message: "The given data was invalid.", errors: problems }, 422)
      return json({
        data: {
          draft_revision: current.draft_revision,
          definition: {},
          preview: {
            valid: true,
            readings: parameters.map((p, i) => ({
              parameter_uuid: p.uuid,
              key: p.key,
              label: p.label,
              data_type: p.data_type,
              unit: p.unit,
              value: matching[i].value,
              quality: "good",
              observed_at: ago(60),
              received_at: ago(60),
              historical: false,
            })),
          },
        },
      })
    }
    if (path.endsWith(`/devices/${deviceId}/activate`)) {
      const body = request.postDataJSON()
      state.calls.push({ step: "activate", body })
      if (body.draft_revision !== current.draft_revision) return json({ message: "Changed." }, 409)
      current = {
        ...current,
        lifecycle: "active",
        deployment_status: "pending",
        desired_configuration_uuid: configurationId,
        draft_revision: current.draft_revision + 1,
        configurations: [
          {
            uuid: configurationId,
            revision: 1,
            definition_hash: "hash",
            profile_artifact_uuid: artifactId,
            profile_uuid: profileId,
            profile_name: profile.name,
            profile_revision: 1,
            created_at: ago(1),
            definition: {
              profile_artifact_uuid: artifactId,
              profile_canonical_json: JSON.stringify(artifact.definition),
              birth_revision: 1,
              source: { candidate_uuid: discovered.uuid },
              mappings: current.draft.mappings,
            },
          },
          ...current.configurations,
        ],
      }
      return json({ data: current }, 202)
    }
    return json({ data: [] })
  })
  return state
}

async function chooseProfile(page: Page) {
  await page.goto(`${base}/devices/${deviceId}/configuration?candidate=99999999-9999-4999-8999-999999999999`)
  await page.getByRole("combobox", { name: "Device profile", exact: true }).click()
  await page.getByRole("option", { name: "Air quality sensor", exact: true }).click()
  await page.getByRole("combobox", { name: "Published revision", exact: true }).click()
  await page.getByRole("option", { name: /^Revision 1/ }).click()
}

const readings = (page: Page) => page.getByRole("table").first()
/** A reading's row in the list; its fields are in the row below while it is open. */
const row = (page: Page, label: string) => readings(page).getByRole("row").filter({ has: page.getByRole("button", { name: new RegExp(`^(Edit|Done with) ${label}$`) }) })
const edit = (page: Page, label: string) => row(page, label).getByRole("button", { name: `Edit ${label}`, exact: true }).click()
const settled = async (page: Page) => {
  await page.waitForFunction(() => document.getAnimations().length === 0)
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])
}
const fits = (page: Page) =>
  expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)

test("a source whose metrics all match applies in one step", async ({ page }) => {
  const state = await setup(page)
  await chooseProfile(page)
  // Each row reads as what is sent and what it is saved as, with a sample, and holds no fields.
  await expect(readings(page).getByRole("rowheader")).toHaveText(["Matched by name · 4"])
  await expect(row(page, "PM2.5")).toContainText("pm2_5")
  await expect(row(page, "PM2.5")).toContainText("Sample 12.5")
  await expect(readings(page).getByRole("combobox")).toHaveCount(0)
  await expect(page.getByText("4 of 4 connected")).toBeVisible()
  // No reading here takes commands, so nothing is said about them.
  await expect(page.getByRole("columnheader", { name: "Commands" })).toHaveCount(0)

  // One row at a time opens for editing.
  await edit(page, "PM2.5")
  await expect(page.getByRole("combobox", { name: "Metric", exact: true })).toHaveText("pm2_5")
  await edit(page, "Temperature")
  await expect(page.getByRole("combobox", { name: "Metric", exact: true })).toHaveText("Temperature")
  await expect(page.getByRole("combobox", { name: "Units", exact: true })).toContainText("Save as sent")
  await settled(page)

  await page.getByRole("button", { name: "Apply", exact: true }).click()
  await expect.poll(() => state.calls.map((c) => c.step)).toEqual(["save", "validate", "activate"])
  expect(state.calls[0].body).toMatchObject({
    draft_revision: 1,
    artifact_uuid: artifactId,
    candidate_uuid: "99999999-9999-4999-8999-999999999999",
    birth_revision: 1,
  })
  expect(state.calls[0].body.mappings.map((m: { metric: string }) => m.metric)).toEqual([
    "pm2_5",
    "pm10",
    "CO2",
    "Temperature",
  ])
  // Each step uses the revision the save returned.
  expect(state.calls[1].body).toEqual({ draft_revision: 2 })
  expect(state.calls[2].body).toMatchObject({ draft_revision: 2 })
  await expect(page.getByText("Draft 2 checked")).toBeVisible()
  await expect(
    page.getByRole("status").filter({ hasText: "Waiting for the runtime to confirm the last request" }),
  ).toBeVisible()
  // Set up now: the first step is a line, and the values the check gave are there on request.
  await expect(page.getByRole("combobox", { name: "Device profile", exact: true })).toHaveCount(0)
  await expect(page.getByRole("heading", { name: "Air quality sensor · revision 1" })).toBeVisible()
  await page.getByRole("button", { name: "Show the values" }).click()
  await expect(page.getByRole("columnheader", { name: "Quality" })).toBeVisible()
  expect(state.errors).toEqual([])
})

test("problems found by the check stop before apply and show on their row", async ({ page }) => {
  const state = await setup(page, {
    problems: {
      "mappings.2": ["The source datatype is incompatible with this profile parameter."],
      runtime: ["The runtime rejected this configuration."],
    },
  })
  await chooseProfile(page)
  await page.getByRole("button", { name: "Apply", exact: true }).click()
  await expect.poll(() => state.calls.map((c) => c.step)).toEqual(["save", "validate"])
  const alert = page.getByRole("alert").filter({ hasText: "Not applied. Fix these first" })
  await expect(alert).toContainText("The runtime rejected this configuration.")
  await expect(alert).toContainText("1 reading needs attention.")
  // Its row is first and open, with the problem on the field it is about.
  await expect(readings(page).getByRole("rowheader")).toHaveText(["Needs attention · 1", "Matched by name · 3"])
  const problem = page.getByText("The source datatype is incompatible with this profile parameter.")
  await expect(problem).toHaveCount(1)
  await expect(page.getByRole("status").filter({ hasText: "Not applied: fix the problems above" })).toBeVisible()

  await page.getByRole("combobox", { name: "Metric", exact: true }).click()
  await page.getByRole("option", { name: "pm10 Sample 20.1" }).click()
  await expect(problem).toHaveCount(0)
  // The row stays under the hand that is changing it, and finds its place once closed.
  await expect(readings(page).getByRole("rowheader").first()).toHaveText("Needs attention · 1")
  await page.getByRole("button", { name: "Done with CO2" }).click()
  await expect(readings(page).getByRole("rowheader")).toHaveText(["Set for this device · 1", "Matched by name · 3"])
  expect(state.errors).toEqual([])
})

test("a partial match asks for what is missing and saves a draft without applying", async ({ page }) => {
  const state = await setup(page, { metrics: matching.filter((m) => m.name !== "CO2") })
  await chooseProfile(page)
  await expect(readings(page).getByRole("rowheader")).toHaveText(["Needs attention · 4"])
  await page.getByRole("button", { name: "Match by name" }).click()
  await expect(readings(page).getByRole("rowheader")).toHaveText(["Needs attention · 1", "Matched by name · 3"])
  await expect(page.getByRole("button", { name: "Match by name" })).toHaveCount(0)
  await expect(page.getByRole("button", { name: "Apply", exact: true })).toBeDisabled()
  await expect(page.getByRole("status").filter({ hasText: "Connect all 4 readings first" })).toBeVisible()
  await settled(page)

  // The missing one opens from its own row, the picker takes the focus, and its list is searched.
  await page.getByRole("button", { name: "Choose a metric for CO2" }).click()
  await expect(page.getByRole("combobox", { name: "Metric", exact: true })).toBeFocused()
  await page.getByRole("combobox", { name: "Metric", exact: true }).click()
  await page.getByRole("combobox", { name: "Search metric" }).fill("temp")
  await expect(page.getByRole("option")).toHaveText(["TemperatureSample 215"])
  await page.keyboard.press("Escape")

  await page.getByRole("button", { name: "Save draft", exact: true }).click()
  await expect.poll(() => state.calls.map((c) => c.step)).toEqual(["save"])
  expect(state.calls[0].body.mappings).toHaveLength(3)
  await expect(page.getByRole("button", { name: "Save draft", exact: true })).toHaveCount(0)
  expect(state.errors).toEqual([])
})

test("an installed device may leave a reading its source never reported unmapped", async ({ page }) => {
  // The adapter announces only what its decoder has seen, as for a tracker without a second probe.
  const state = await setup(page, { metrics: matching.filter((m) => m.name !== "CO2"), installed: true })
  await chooseProfile(page)
  await page.getByRole("button", { name: "Match by name" }).click()
  await expect(readings(page).getByRole("rowheader")).toHaveText(["Matched by name · 3", "Not sent by this device yet · 1"])
  await expect(page.getByRole("status").filter({ hasText: "readings first" })).toHaveCount(0)
  await page.getByRole("button", { name: "Apply", exact: true }).click()
  await expect.poll(() => state.calls.map((c) => c.step)).toEqual(["save", "validate", "activate"])
  expect(state.calls[0].body.mappings).toHaveLength(3)
  expect(state.errors).toEqual([])
})

/** A device in use: configuration 2 is applied, and its adapter turned every conversion off. */
function inUse() {
  const commandable = { ...artifact, definition: { ...artifact.definition, parameters: parameters.map((p) => ({ ...p, accepts_command: p.key === "co2" })) } }
  const map = (index: number, metric: string) => ({
    parameter_uuid: parameters[index].uuid,
    metric,
    command_metric: metric === "CO2" ? "CO2" : null,
    conversion_mode: "none",
    ingress_conversion: null,
  })
  const mappings = [map(0, "pm2_5"), map(1, "pm10"), map(2, "CO2"), map(3, "Temperature")]
  const configuration = (uuid: string, revision: number, kept: typeof mappings) => ({
    uuid,
    revision,
    definition_hash: "hash" + revision,
    profile_artifact_uuid: artifactId,
    profile_uuid: profileId,
    profile_name: profile.name,
    profile_revision: 1,
    created_at: ago(86400 * (4 - revision)),
    definition: {
      profile_artifact_uuid: artifactId,
      profile_canonical_json: JSON.stringify(commandable.definition),
      birth_revision: 1,
      source: { candidate_uuid: "99999999-9999-4999-8999-999999999999" },
      mappings: kept,
    },
  })
  return {
    ...device,
    lifecycle: "active",
    presence: "online",
    deployment_status: "applied",
    draft_revision: 5,
    desired_configuration_uuid: configurationId,
    applied_configuration_uuid: configurationId,
    last_applied_configuration_uuid: configurationId,
    draft: { artifact_uuid: artifactId, candidate_uuid: "99999999-9999-4999-8999-999999999999", birth_revision: 1, mappings },
    draft_artifact: commandable,
    configurations: [
      configuration(configurationId, 2, mappings),
      configuration("45454545-4545-4454-8454-454545454545", 1, mappings.slice(0, 2)),
    ],
  }
}
const stamped = [...matching, { name: "firmware", datatype: "String", value: "1.4" }].map((m) => ({ ...m, timestamp: ago(7200) }))

test("a device in use is read first, and a change is named before it is applied", async ({ page }) => {
  const state = await setup(page, { start: inUse(), metrics: stamped as typeof matching })
  await page.goto(`${base}/devices/${deviceId}/configuration`)
  await expect(page.getByRole("heading", { name: "Air quality sensor · revision 1" })).toBeVisible()
  await expect(page.getByText("Fed by air-1 · Office gateway")).toBeVisible()
  await expect(page.getByText("Configuration 2 applied")).toBeVisible()
  // No fields, no steps, and no bar while nothing is left to apply.
  await expect(page.getByRole("combobox")).toHaveCount(0)
  await expect(page.getByRole("button", { name: "Apply", exact: true })).toHaveCount(0)
  // A conversion its adapter turned off is not a choice someone made for this device.
  await expect(readings(page).getByRole("rowheader")).toHaveText(["Matched by name · 4"])
  await expect(row(page, "CO2")).toContainText("Allowed")
  await expect(row(page, "PM10")).toContainText("Read only")
  await expect(page.getByText("Sent but not saved: firmware")).toBeVisible()
  await expect(page.getByText(/Samples are from when the device last announced what it sends, 2 h ago/)).toBeVisible()
  await settled(page)

  // The whole row opens it; a conversion shows what the sample becomes.
  await row(page, "Temperature").getByText("Sample 215").click()
  await page.getByRole("combobox", { name: "Units", exact: true }).click()
  await page.getByRole("option", { name: "Convert for this device" }).click()
  await page.getByLabel("Multiplier", { exact: true }).fill("0.1")
  await expect(row(page, "Temperature")).toContainText("21.5 °C, converted × 0.1")
  await expect(page.getByText("1 change not applied")).toBeVisible()
  await expect(page.getByRole("list", { name: "Changes not applied" })).toHaveText("Temperature: converted × 0.1")
  await settled(page)
  await page.screenshot({ path: test.info().outputPath("configuration-editing.png"), fullPage: true })

  await page.getByRole("button", { name: "Discard", exact: true }).click()
  await expect(page.getByText("1 change not applied")).toHaveCount(0)

  // Commands that went to the reading's own metric follow it to another.
  await edit(page, "CO2")
  await page.getByRole("combobox", { name: "Metric", exact: true }).click()
  await page.getByRole("option", { name: "Temperature Sample 215" }).click()
  await expect(page.getByRole("combobox", { name: "Commands", exact: true })).toHaveText("Allowed")
  await expect(page.getByRole("list", { name: "Changes not applied" })).toHaveText("CO2: comes from Temperature instead of CO2")
  await page.getByRole("button", { name: "Apply", exact: true }).click()
  await page.getByRole("alertdialog").getByRole("button", { name: "Apply", exact: true }).click()
  await expect.poll(() => state.calls.map((c) => c.step)).toEqual(["save", "validate", "activate"])
  expect(state.calls[0].body.mappings[2]).toMatchObject({ metric: "Temperature", command_metric: "Temperature" })
  expect(state.errors).toEqual([])
})

test("history says what each configuration changed and rolls back", async ({ page }) => {
  const state = await setup(page, { start: inUse() })
  await page.goto(`${base}/devices/${deviceId}/configuration`)
  await page.getByRole("button", { name: "History" }).click()
  const history = page.getByRole("dialog", { name: "Configuration history" })
  await expect(history.getByRole("listitem", { name: "Configuration 2" })).toContainText("Connected: CO2, Temperature")
  await expect(history.getByRole("listitem", { name: "Configuration 2" })).toContainText("Applied")
  await expect(history.getByRole("listitem", { name: "Configuration 1" })).toContainText("2 readings connected.")
  await settled(page)
  await history.getByRole("button", { name: "Roll back to configuration 1" }).click()
  await page.getByRole("alertdialog", { name: "Restore a historical configuration?" }).getByRole("button", { name: "Request rollback" }).click()
  await expect.poll(() => state.calls.map((c) => c.step)).toEqual(["activate"])
  expect(state.calls[0].body).toMatchObject({ rollback_configuration_uuid: "45454545-4545-4454-8454-454545454545" })
  expect(state.errors).toEqual([])
})

test("changing the profile or source brings its fields back", async ({ page }) => {
  await setup(page, { start: inUse() })
  await page.goto(`${base}/devices/${deviceId}/configuration`)
  await page.getByRole("button", { name: "Change profile or source" }).click()
  await expect(page.getByRole("combobox", { name: "Device profile", exact: true })).toContainText("Air quality sensor")
  await expect(page.getByRole("combobox", { name: "Discovered source", exact: true })).toContainText("air-1")
  await page.getByRole("button", { name: "Done", exact: true }).click()
  await expect(page.getByRole("combobox", { name: "Device profile", exact: true })).toHaveCount(0)
})

test("the configuration fits a phone, open and closed", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 700 })
  await setup(page, { start: inUse() })
  await page.goto(`${base}/devices/${deviceId}/configuration`)
  await expect(row(page, "CO2")).toContainText("Commands: allowed")
  await fits(page)
  const table = readings(page).locator("xpath=..")
  await expect.poll(() => table.evaluate((box) => box.scrollWidth <= box.clientWidth)).toBe(true)
  await edit(page, "CO2")
  await expect(page.getByRole("combobox", { name: "Commands", exact: true })).toBeVisible()
  await expect.poll(() => table.evaluate((box) => box.scrollWidth <= box.clientWidth)).toBe(true)
  await fits(page)
  await page.screenshot({ path: test.info().outputPath("configuration-phone.png"), fullPage: true })
})

test("an open row's fields line up with the columns they change", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await setup(page, { start: inUse() })
  await page.goto(`${base}/devices/${deviceId}/configuration`)
  const box = async (name: string) => (await page.getByRole("combobox", { name, exact: true }).boundingBox())!
  // Where a column's text starts: its heading's box and padding.
  const column = (name: string) =>
    page.getByRole("columnheader", { name, exact: true }).evaluate((cell) => cell.getBoundingClientRect().left + parseFloat(getComputedStyle(cell).paddingLeft))
  const metricColumn = await column("The device sends")
  const savedColumn = await column("Saved as")
  const commandColumn = await column("Commands")

  await edit(page, "PM10")
  let metric = await box("Metric")
  const units = await box("Units")
  expect([units.y, units.height]).toEqual([metric.y, metric.height])
  expect(metric.x).toBeCloseTo(metricColumn, 0)
  expect(units.x).toBeCloseTo(savedColumn, 0)
  // Opening a row moves no column.
  expect(await column("Saved as")).toBe(savedColumn)

  await edit(page, "CO2")
  metric = await box("Metric")
  const commands = await box("Commands")
  expect([commands.y, commands.height]).toEqual([metric.y, metric.height])
  expect(commands.x).toBeCloseTo(commandColumn, 0)
  await expect(page.getByText("Saved as sent, in ppm.")).toBeVisible()

  // Another target is asked for only by who wants one, under the choice that asks for it.
  await expect(page.getByRole("combobox", { name: "Send commands to" })).toHaveCount(0)
  await page.getByRole("combobox", { name: "Commands", exact: true }).click()
  await page.getByRole("option", { name: "Sent to another metric" }).click()
  const target = await box("Send commands to")
  expect([target.x, target.width]).toEqual([commands.x, commands.width])
  await page.getByRole("combobox", { name: "Send commands to" }).click()
  await expect(page.getByRole("option", { name: /^CO2/ })).toHaveCount(0)
  await page.getByRole("option", { name: "pm10 Sample 20.1" }).click()
  await expect(row(page, "CO2")).toContainText("Sent to pm10")
  await settled(page)
  await page.screenshot({ path: test.info().outputPath("configuration-commands.png") })
  await page.getByRole("combobox", { name: "Commands", exact: true }).click()
  await page.getByRole("option", { name: "Off", exact: true }).click()
  await expect(page.getByRole("list", { name: "Changes not applied" })).toHaveText("CO2: commands off")

  // Narrower than that they stack, at one edge and one width.
  await page.setViewportSize({ width: 1024, height: 900 })
  // The new size arrives before the page has drawn for it.
  await expect(async () => {
    metric = await box("Metric")
    const stacked = await box("Commands")
    expect(stacked.y).toBeGreaterThan(metric.y + metric.height)
    expect([stacked.x, stacked.width]).toEqual([metric.x, metric.width])
  }).toPass()
  await settled(page)
  await page.screenshot({ path: test.info().outputPath("configuration-stacked.png") })
})
