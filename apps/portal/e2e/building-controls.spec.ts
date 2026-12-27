import AxeBuilder from "@axe-core/playwright"
import { test, expect, type Page } from "@playwright/test"

/**
 * Controls of a blind group collected from a building's server (spec 040), against a
 * mocked API: its position follows the setpoint only out of automatic, so a setpoint set
 * while the mode is Auto offers to take it out of automatic as well (US2 scenario 5),
 * and an observed setpoint shows the blind still moving (edge case).
 */
const org = "08b842d4-dbe9-44b7-a82f-8409bf31401a",
  deviceId = "21111111-1111-4111-8111-111111111111",
  configuration = "24444444-4444-4444-8444-444444444444"
const parameter = (uuid: string, key: string, label: string, extra: Record<string, unknown>) => ({
  uuid, key, label, kind: "measurement", data_type: "number", unit: null, reports_state: true, accepts_command: false, display: null, ...extra,
})
const blindProfile = {
  schema_version: "device-profile.v2",
  profile: { uuid: "p0000000-0000-4000-8000-000000000001", code: "blind-groups", name: "Blind groups", revision: 2 },
  parameters: [
    parameter("a0000000-0000-4000-8000-000000000001", "position", "Position", { unit: "%" }),
    parameter("a0000000-0000-4000-8000-000000000002", "position_setpoint", "Position setpoint", { unit: "%", accepts_command: true, display: { min: 0, max: 100, widget: "slider" } }),
    parameter("a0000000-0000-4000-8000-000000000003", "mode", "Mode", { kind: "state", data_type: "integer", accepts_command: true, display: { options: [0, 1] } }),
  ],
  calculations: [],
  alarm_templates: [],
}

async function setup(page: Page, profile = blindProfile) {
  const state: Record<string, number> = { position: 0, position_setpoint: 0, mode: 0 }
  const sent: Array<Record<string, unknown>> = []
  const commands: Array<Record<string, unknown>> = []
  const errors: string[] = []
  page.on("pageerror", (error) => errors.push(error.message))
  await page.route("**/api/**", async (route) => {
    const p = new URL(route.request().url()).pathname
    const json = (data: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) })
    const organization = { uuid: org, name: "Acme", slug: "acme", capabilities: { devices: { view: true, manage: true, command: true } } }
    if (p.endsWith("/context")) return json({ data: organization })
    if (p === "/api/v1/me")
      return json({ data: { id: 1, name: "Operator", email: "operator@example.test", email_verified_at: "2026-01-01", capabilities: { platform_administration: false }, organizations: [organization] } })
    if (p.endsWith("/commands/send")) {
      const request = route.request().postDataJSON()
      sent.push(request)
      const key = profile.parameters.find((x) => x.uuid === request.parameter_uuid)!.key
      const command = { ...request, uuid: `command-${sent.length}`, actor_name: "Operator", application: null, status: "pending", created_at: new Date().toISOString(),
        confirmed_at: new Date().toISOString(), completed_at: null, expires_at: new Date(Date.now() + 30000).toISOString(), diagnostic: null, reason: null, origin: null }
      commands.unshift(command)
      await json({ data: command }, 201)
      // The building takes the value; the blind itself moves slowly.
      setTimeout(() => {
        command.status = "observed"
        state[key] = request.value
      }, 600)
      return
    }
    if (p.endsWith("/commands")) return json({ data: commands })
    if (p.endsWith("/overrides")) return json({ data: [] })
    if (p.endsWith("/measurements/latest"))
      return json({
        configuration_uuid: configuration,
        presence: "online",
        data: profile.parameters.map((x) => ({ parameter_uuid: x.uuid, key: x.key, label: x.label, data_type: x.data_type, unit: x.unit, value: state[x.key],
          quality: "good", received_at: new Date().toISOString(), observed_at: new Date().toISOString(), historical: false })),
      })
    if (p.endsWith(`/devices/${deviceId}`))
      return json({
        data: {
          uuid: deviceId, code: "l03-bld-1", name: "L03-BLD-1", lifecycle: "active", deployment_status: "applied", deployment_generation: 3, state_revision: 1, presence: "online",
          applied_configuration_uuid: configuration,
          override_points: [{ parameter_key: "mode", automatic: 0 }],
          override_default_duration: "one_hour",
          building_writes: { allowed: true, reason: null, message: null, state_within_seconds: 630, connection: { uuid: "c0000000-0000-4000-8000-000000000001", name: "Example Tower BMS" } },
          configurations: [{ uuid: configuration, revision: 3, definition: { profile_canonical_json: JSON.stringify(profile),
            mappings: profile.parameters.map((x) => ({ parameter_uuid: x.uuid, metric: x.key, command_metric: x.accepts_command ? x.key : null })) } }],
        },
      })
    if (p.endsWith("/devices")) return json({ data: [{ uuid: deviceId, name: "L03-BLD-1" }], meta: { current_page: 1, last_page: 1, total: 1 } })
    return json({ data: [] })
  })
  return { state, sent, errors }
}

test("a setpoint set in automatic offers to take the equipment out of automatic and set it, as two commands", async ({ page }) => {
  const { state, sent, errors } = await setup(page)
  const profile = blindProfile
  await page.goto(`/organizations/${org}/devices/${deviceId}/control`)
  const setpoint = page.getByRole("spinbutton", { name: "Position setpoint" })
  await expect(setpoint).toBeEnabled()
  await setpoint.fill("60")
  await setpoint.press("Enter")

  const hint = page.getByRole("alert").filter({ hasText: "is in automatic" })
  await expect(hint).toContainText("L03-BLD-1 is in automatic (Mode), and may not follow Position setpoint until it is taken out of automatic.")
  expect(sent).toEqual([])
  expect((await new AxeBuilder({ page }).include(".device-controls-container").analyze()).violations).toEqual([])

  await hint.getByRole("button", { name: "Take out of automatic for 1 hour and set 60 %" }).click()
  await expect.poll(() => sent.length).toBe(2)
  // The mode first, with its override time, then the setpoint: two commands, each logged.
  expect(sent[0]).toMatchObject({ parameter_uuid: profile.parameters[2].uuid, value: 1, override: { duration: "one_hour" } })
  expect(sent[1]).toMatchObject({ parameter_uuid: profile.parameters[1].uuid, value: 60 })
  expect(sent[1]).not.toHaveProperty("override")
  await expect(hint).toHaveCount(0)

  // Observed: the setpoint is 60 and the blind is on its way.
  await expect(page.getByText("Position is at 0 %, still moving to 60 %.")).toBeVisible()
  state.position = 60
  await expect(page.getByText("still moving")).toHaveCount(0)
  expect(errors).toEqual([])
})

test("a double click takes the equipment out of automatic and sets it once", async ({ page }) => {
  const { sent } = await setup(page)
  await page.goto(`/organizations/${org}/devices/${deviceId}/control`)
  const setpoint = page.getByRole("spinbutton", { name: "Position setpoint" })
  await setpoint.fill("60")
  await setpoint.press("Enter")
  await page.getByRole("button", { name: "Take out of automatic for 1 hour and set 60" }).dblclick()
  await expect.poll(() => sent.length).toBe(2)
  await expect(page.getByText("already being sent")).toHaveCount(0)
  // Both observed, and nothing more follows.
  await expect(page.getByText("Position is at 0 %, still moving to 60 %.")).toBeVisible()
  expect(sent.map((command) => command.value)).toEqual([1, 60])
})

test("set only sends the value alone, and out of automatic nothing is asked", async ({ page }) => {
  const { state, sent } = await setup(page)
  const profile = blindProfile
  await page.goto(`/organizations/${org}/devices/${deviceId}/control`)
  const setpoint = page.getByRole("spinbutton", { name: "Position setpoint" })
  await setpoint.fill("30")
  await setpoint.press("Enter")
  await page.getByRole("button", { name: "Set 30 % only" }).click()
  await expect.poll(() => sent.length).toBe(1)
  expect(sent[0]).toMatchObject({ parameter_uuid: profile.parameters[1].uuid, value: 30 })

  state.mode = 1
  await expect.poll(async () => (await page.getByRole("status").allTextContents()).join(" ")).not.toContain("Setting to")
  await setpoint.fill("40")
  await setpoint.press("Enter")
  await expect.poll(() => sent.length).toBe(2)
  await expect(page.getByRole("alert").filter({ hasText: "is in automatic" })).toHaveCount(0)
})

test("a mode the building names reads Auto and Manual, and still sends its number", async ({ page }) => {
  // The device type labels the server's states (display.states); the choices stay 0 and 1.
  const labelled = {
    ...blindProfile,
    parameters: blindProfile.parameters.map((p) =>
      p.key === "mode" ? { ...p, display: { options: [0, 1], states: [{ value: 0, label: "Auto" }, { value: 1, label: "Manual" }] } } : p),
  }
  const { state, sent, errors } = await setup(page, labelled)
  await page.goto(`/organizations/${org}/devices/${deviceId}/control`)
  const mode = page.getByRole("radiogroup", { name: "Mode" })
  await expect(mode.getByRole("radio", { name: "Auto" })).toBeChecked()
  await expect(mode.getByRole("radio", { name: "0" })).toHaveCount(0)
  await expect(page.getByRole("spinbutton", { name: "Position setpoint" })).toBeEnabled()
  await mode.getByRole("radio", { name: "Manual" }).click()
  await expect.poll(() => sent.length).toBe(1)
  expect(sent[0]).toMatchObject({ parameter_uuid: labelled.parameters[2].uuid, value: 1, override: { duration: "one_hour" } })
  await expect.poll(() => state.mode).toBe(1)
  await expect(mode.getByRole("radio", { name: "Manual" })).toBeChecked()
  expect(errors).toEqual([])
})

test("says so when what is overridden cannot be read", async ({ page }) => {
  await setup(page)
  await page.route("**/api/**/overrides", (route) => route.fulfill({ status: 500, json: { message: "Overrides are unavailable." } }))
  await page.goto(`/organizations/${org}/devices/${deviceId}/control`)
  await expect(page.getByText("Overrides are unavailable.")).toBeVisible()
  await expect(page.getByText("Which points are overridden could not be read.")).toBeVisible()
  // Nothing reads as free to take out of automatic, and nothing is sent blind.
  await expect(page.getByRole("spinbutton", { name: "Position setpoint" })).toBeDisabled()
  await expect(page.getByRole("radiogroup", { name: "Mode" }).getByRole("radio").first()).toBeDisabled()
  await expect(page.getByText("Take out of automatic for")).toHaveCount(0)
})
