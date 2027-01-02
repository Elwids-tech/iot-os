import AxeBuilder from "@axe-core/playwright"
import { test, expect, type Page } from "@playwright/test"
import { mockBranding } from "./branding-mock"

/** The Overrides page (spec 040 US4), against a mocked API: what is out of automatic, by whom, until when. */
const org = "a0000000-0000-4000-8000-000000000001"
const blind = "b0000000-0000-4000-8000-000000000001"
const unit = "b0000000-0000-4000-8000-000000000002"
const yard = "b0000000-0000-4000-8000-000000000003"
const mode = "c0000000-0000-4000-8000-000000000001"
const now = Date.now()
const at = (seconds: number) => new Date(now + seconds * 1000).toISOString()

const override = (values: Record<string, unknown>) => ({
  uuid: "d0000000-0000-4000-8000-000000000001",
  made: "platform",
  device: { uuid: blind, name: "L03 blind group east" },
  parameter_uuid: mode,
  parameter_key: "mode",
  parameter_name: "Mode",
  value: 1,
  automatic: 0,
  value_label: null,
  automatic_label: null,
  made_by: { user_id: 7, name: "Ada Operator" },
  automation: null,
  command_uuid: "e0000000-0000-4000-8000-000000000001",
  started_at: at(-600),
  seen_at: null,
  release_at: at(3000),
  releasing: false,
  release_failed_at: null,
  release_failure: null,
  released_at: null,
  ended: null,
  released_by: null,
  can_release: true,
  ...values,
})

const open = [
  // The building's server names the mode's states: the device type labels them.
  override({ value_label: "Manual", automatic_label: "Auto" }),
  override({
    uuid: "d0000000-0000-4000-8000-000000000002",
    device: { uuid: unit, name: "L05 air handling unit" },
    made_by: { user_id: 9, name: "Grace Lead" },
    automation: { uuid: "f0000000-0000-4000-8000-000000000001", name: "Cool the plant room" },
    release_at: at(-900),
    release_failed_at: at(-890),
    release_failure: "Writing is turned off on the connection Example Tower BMS.",
    can_release: false,
  }),
  override({ uuid: null, made: "building", device: { uuid: yard, name: "B1 yard lights" }, made_by: null, command_uuid: null, started_at: null, seen_at: at(-45), release_at: null }),
]
const ended = [override({ uuid: "d0000000-0000-4000-8000-000000000004", released_at: at(-60), ended: "duration", can_release: false })]

async function setup(page: Page, options: { manage?: boolean } = {}) {
  const errors: string[] = []
  page.on("pageerror", (error) => errors.push(error.message))
  const calls: Array<{ method: string; path: string; body: unknown }> = []
  let rows = open
  let fallback = "four_hours"
  const organization = {
    uuid: org,
    name: "Example Tower",
    slug: "example-tower",
    capabilities: {
      manage_administration: false,
      features: { device_adapters: true },
      devices: { view: true, manage: options.manage ?? true, command: true, release_override: false },
    },
  }
  await page.route("**/api/**", async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname
    const json = (data: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) })
    if (request.method() !== "GET") calls.push({ method: request.method(), path, body: request.postDataJSON() })
    if (path === "/api/v1/me")
      return json({ data: { id: 7, name: "Ada Operator", email: "ada@example.test", email_verified_at: at(-86_400), capabilities: { platform_administration: false }, organizations: [organization] } })
    if (path === `/api/v1/organizations/${org}/context`) return json({ data: organization })
    if (path === `/api/v1/organizations/${org}/overrides`)
      return json({ data: url.searchParams.get("state") === "ended" ? ended : rows, meta: { default_duration: fallback, durations: ["one_hour", "four_hours", "next_morning", "until_released"] } })
    if (path === `/api/v1/organizations/${org}/devices/${blind}/overrides/release`) {
      rows = rows.filter((row) => row.device.uuid !== blind)
      return json({ data: { uuid: "e0000000-0000-4000-8000-000000000009", status: "pending", value: 0 } }, 201)
    }
    if (path === `/api/v1/organizations/${org}/settings/override-duration`) {
      fallback = (request.postDataJSON() as { default_duration: string }).default_duration
      return json({ data: { default_duration: fallback } })
    }
    if (path.endsWith("/runtime-status"))
      return json({ data: { state: "operational", live_data: "available", automations: "running", automation_fault: null, since: null, checked_at: at(0) } })
    return json({ data: [], meta: { current_page: 1, last_page: 1, total: 0 } })
  })
  await mockBranding(page)
  return { errors, calls }
}

test("lists what is out of automatic, why one was not released, and what was overridden at the building", async ({ page }) => {
  const { errors, calls } = await setup(page)
  await page.goto(`/organizations/${org}/overrides`)
  await expect(page.getByRole("heading", { name: "Overrides", level: 1 })).toBeVisible()
  await expect(page.getByRole("navigation", { name: "Workspace" }).getByRole("link", { name: "Overrides" })).toHaveAttribute("aria-current", "page")

  const table = page.getByRole("table", { name: "Overrides" })
  const row = (name: string) => table.getByRole("row").filter({ hasText: name })
  await expect(row("L03 blind group east")).toContainText("Overridden")
  await expect(row("L03 blind group east")).toContainText("Ada Operator")
  await expect(row("L03 blind group east")).toContainText("Set to Manual · automatic is Auto")
  // A point whose device type has no labels shows its numbers.
  await expect(row("L05 air handling unit")).toContainText("Set to 1 · automatic is 0")
  // The release that failed says why, and somebody else's override offers this person no Release.
  await expect(row("L05 air handling unit")).toContainText("Not released")
  await expect(row("L05 air handling unit")).toContainText("Writing is turned off on the connection Example Tower BMS.")
  await expect(row("L05 air handling unit")).toContainText("Was due")
  // An automation's override names the automation, with a link to it, and who approved it.
  await expect(row("L05 air handling unit")).toContainText("Cool the plant room, approved by Grace Lead")
  await expect(row("L05 air handling unit").getByRole("link", { name: "Cool the plant room" })).toHaveAttribute("href", `/organizations/${org}/automation/f0000000-0000-4000-8000-000000000001`)
  await expect(row("L05 air handling unit").getByRole("button", { name: /^Actions for/ })).toHaveCount(0)
  // Made at the building: no person, no start, and nothing ends it by itself.
  await expect(row("B1 yard lights")).toContainText("Overridden at the building")
  await expect(row("B1 yard lights")).toContainText("At the building")
  await expect(row("B1 yard lights")).toContainText("Until somebody puts it back")

  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])

  await row("L03 blind group east").getByRole("button", { name: "Actions for L03 blind group east, Mode" }).click()
  await page.getByRole("menuitem", { name: "Release to automatic" }).click()
  const dialog = page.getByRole("alertdialog")
  await expect(dialog).toContainText("Sends Auto to Mode, which puts the equipment back in automatic.")
  await dialog.getByRole("button", { name: "Release" }).click()
  // The open dialog hides the table, so the row counts as gone before the request is sent.
  await expect.poll(() => calls).toContainEqual({ method: "POST", path: `/api/v1/organizations/${org}/devices/${blind}/overrides/release`, body: { parameter_uuid: mode } })
  await expect(dialog).toHaveCount(0)
  await expect(row("L03 blind group east")).toHaveCount(0)

  await page.getByRole("radio", { name: "Ended" }).click()
  await expect(row("L03 blind group east")).toContainText("Released when its time ended")
  expect(errors).toEqual([])
})

test("the duration offered first is the organization's, changed by a person who manages devices", async ({ page }) => {
  const { errors, calls } = await setup(page)
  await page.goto(`/organizations/${org}/overrides`)
  const picker = page.getByRole("combobox", { name: "Offered first" })
  await expect(picker).toContainText("4 hours")
  await picker.click()
  await page.getByRole("option", { name: /Until the next morning/ }).click()
  await expect(picker).toContainText("Until the next morning")
  await expect.poll(() => calls).toContainEqual({ method: "PUT", path: `/api/v1/organizations/${org}/settings/override-duration`, body: { default_duration: "next_morning" } })
  expect(errors).toEqual([])
})

test("a person who does not manage devices sees the default and cannot change it", async ({ page }) => {
  await setup(page, { manage: false })
  await page.goto(`/organizations/${org}/overrides`)
  await expect(page.getByRole("combobox", { name: "Offered first" })).toBeDisabled()
})
