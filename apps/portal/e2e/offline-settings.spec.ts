import AxeBuilder from "@axe-core/playwright"
import { expect, test, type Locator, type Page } from "@playwright/test"
import { mockBranding } from "./branding-mock"

/** Offline settings and mutes (spec 018, US5), against a mocked API that keeps what is saved. */
const org = "a0000000-0000-4000-8000-000000000001"
const profile = "b0000000-0000-4000-8000-000000000001"
const device = "d0000000-0000-4000-8000-000000000001"
const place = "e0000000-0000-4000-8000-000000000001"
const base = `/organizations/${org}`
const ago = (seconds: number) => new Date(Date.now() - seconds * 1000).toISOString()

const nothing = { enabled: null, style: null, offline_after_seconds: null, grace_seconds: null, severity: null }
const defaults = { enabled: true, style: "stays_connected", offline_after_seconds: null, grace_seconds: 120, severity: "warning" }
type Settings = Record<keyof typeof nothing, unknown>
type Mute = { uuid: string; target: { type: string; uuid: string; name: string }; until: string; ended_at: string | null } & Record<string, unknown>

async function setup(page: Page, options: { manage?: boolean; profile?: Partial<Settings>; fed?: boolean; mutes?: Mute[] } = {}) {
  const manage = options.manage ?? true
  const state = {
    errors: [] as string[],
    settings: { ...nothing, ...options.profile } as Settings,
    revision: 3,
    overrides: { ...nothing } as Settings,
    deviceRevision: 0,
    saves: [] as Record<string, unknown>[],
    mutes: options.mutes ?? ([] as Mute[]),
    asked: [] as Record<string, unknown>[],
    alertQueries: [] as URLSearchParams[],
  }
  page.on("pageerror", (error) => state.errors.push(error.message))
  const organization = {
    uuid: org,
    name: "Example Waterworks",
    slug: "example-waterworks",
    capabilities: {
      devices: { view: true, manage, connections: manage, activate: manage, command: manage },
      entities: { view: true, manage: false, manage_types: false },
      device_profiles: { view_any: true, view: true, create: manage, update: manage, delete_draft: manage, validate: false, publish: manage },
    },
  }
  const profileDetail = {
    uuid: profile, code: "river-pump", name: "River pump", category: null, description: null, extensions: {}, status: "published", revision: 1,
    draft_revision: 1, updated_at: ago(86400), devices_count: 3, parameter_groups: [], parameters: [], active_artifact: null,
  }
  const names: Record<string, string> = { [device]: "Intake pump", [profile]: "River pump", [place]: "Pump house" }
  const checked = () => {
    const after = state.overrides.offline_after_seconds ?? state.settings.offline_after_seconds
    return typeof after === "number" && after < 3600
      ? { device_uuid: device, name: names[device], reporting_interval_seconds: 3600, poll_interval_seconds: null, offline_after_seconds: after, suggested_offline_after_seconds: 10800 }
      : null
  }
  const active = () => state.mutes.filter((mute) => !mute.ended_at)
  const profileAnswer = () => ({
    revision: state.revision, settings: state.settings, defaults, devices_total: 3, devices_overriding: 1,
    reporting_check: { available: true, total: checked() ? 1 : 0, devices: checked() ? [checked()] : [] },
  })
  const deviceAnswer = () => {
    const effective: Record<string, unknown> = { poll_interval_seconds: null }
    const from: Record<string, unknown> = {}
    for (const key of Object.keys(nothing) as (keyof Settings)[]) {
      effective[key] = state.overrides[key] ?? state.settings[key] ?? defaults[key]
      from[key] = state.overrides[key] !== null ? "device" : state.settings[key] !== null ? "profile" : key === "offline_after_seconds" ? "automatic" : "default"
    }
    if (options.fed) {
      effective.style = "connects_to_report"
      from.style = "adapter"
    }
    return {
      revision: state.deviceRevision, overrides: state.overrides, effective, inherited_from: from, style_locked: options.fed ? { reason: "adapter" } : null,
      state: {
        state: "monitored", monitoring_since: ago(86400), last_heard_at: ago(600), last_observed_at: ago(610), anchor_at: ago(600), reporting_interval_seconds: 3600,
        readings_counted: 64, poll_interval_seconds: null, offline_after_seconds: effective.offline_after_seconds ?? 10800,
        offline_after_automatic: effective.offline_after_seconds === null, suppressed_by_gateway: false, interruption: null, before_monitoring: false,
      },
      warning: checked(), alert: null, mute: active().at(-1) ?? null,
    }
  }
  await page.route("**/api/**", async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname.replace(`/api/v1/organizations/${org}`, "")
    const json = (data: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) })
    const list = (data: unknown[]) => json({ data, meta: { current_page: 1, last_page: 1, total: data.length } })
    const body = request.method() === "GET" ? {} : ((request.postDataJSON() ?? {}) as Record<string, unknown>)
    if (path === "/api/v1/me")
      return json({ data: { id: 7, name: "Asha", email: "asha@example.test", email_verified_at: "2026-01-01", capabilities: { platform_administration: false }, organizations: [organization] } })
    if (path === "/context") return json({ data: organization })
    if (path === `/device-profiles/${profile}/connectivity`) {
      if (request.method() === "PUT") {
        state.saves.push(body)
        if (body.revision !== state.revision)
          return json({ message: "These offline settings were changed by someone else. Reload them and try again." }, 409)
        const { revision: _, ...settings } = body
        state.settings = settings as Settings
        state.revision++
      }
      return json({ data: profileAnswer() })
    }
    if (path === `/devices/${device}/connectivity`) {
      if (request.method() === "PUT") {
        state.saves.push(body)
        state.overrides = body.overrides as Settings
        state.deviceRevision++
      }
      return json({ data: deviceAnswer() })
    }
    if (path === "/connectivity/mutes" && request.method() === "POST") {
      state.asked.push(body)
      const mute: Mute = {
        uuid: String(body.uuid), target: { type: String(body.target_type), uuid: String(body.target_uuid), name: names[String(body.target_uuid)] }, until: String(body.until),
        reason: body.reason, created_by: { user_id: 7, name: "Asha" }, created_at: ago(0), ended_at: null,
      }
      state.mutes.push(mute)
      return json({ data: mute }, 201)
    }
    if (path === "/connectivity/mutes")
      return json({ data: active().filter((mute) => !url.searchParams.get("target_uuid") || mute.target.uuid === url.searchParams.get("target_uuid")) })
    const ended = /^\/connectivity\/mutes\/([^/]+)\/end$/.exec(path)?.[1]
    if (ended) {
      const mute = state.mutes.find((one) => one.uuid === ended)!
      mute.ended_at = ago(0)
      return json({ data: mute })
    }
    if (path === "/alerts") {
      state.alertQueries.push(url.searchParams)
      return list([])
    }
    if (path === `/device-profiles/${profile}`) return json({ data: profileDetail })
    if (path === "/device-profiles") return list([profileDetail])
    if (path === `/devices/${device}`)
      return json({
        data: {
          uuid: device, code: "intake-pump", name: "Intake pump", description: null, serial_number: null, tags: [], attributes: {}, lifecycle: "active", presence: "online",
          deployment_status: "applied", draft_revision: 1, state_revision: 1, desired_configuration_uuid: "c1", applied_configuration_uuid: "c1", last_applied_configuration_uuid: "c1",
          diagnostic: null, last_seen_at: ago(600), operation: null, candidate: null, site: null, entity: null, retention: { days: 90, source: "platform" }, draft: null, draft_artifact: null,
          profile: { uuid: profile, name: "River pump", revision: 1 },
          configurations: [{ uuid: "c1", revision: 1, definition_hash: "hash", profile_artifact_uuid: "a1", profile_uuid: profile, profile_name: "River pump", profile_revision: 1, created_at: ago(86400),
            definition: { profile_canonical_json: JSON.stringify({ profile: { uuid: profile, name: "River pump" }, parameters: [] }), mappings: [] } }],
        },
      })
    if (path === `/devices/${device}/onboarding`) return json({ data: null })
    if (path === `/entities/${place}`)
      return json({
        data: {
          uuid: place, name: "Pump house", path: "River site/Pump house", path_name: "River-site/Pump-house", icon: null, type: { key: "site", name: "Site" }, parent_uuid: null, ancestors: [],
          outside_rules: [], archived_at: null, effective_timezone: "UTC", timezone: null, description: null, children_count: 0, devices_count: 1, members: [], groups: [],
        },
      })
    // A phone asks whether the assistant is on, for its tab.
    if (path === "/assistant/settings")
      return json({ data: { enabled: false, provider: { id: "openai", label: "OpenAI" }, kinds: {}, readings: { enabled: false, may_change: false }, supported_extensions: [], max_file_bytes: 1000 } })
    if (path.endsWith("/measurements/latest")) return json({ data: [], presence: "online" })
    return list([])
  })
  await mockBranding(page)
  return state
}

const panel = (page: Page, title: string) => page.locator("section").filter({ has: page.getByRole("heading", { name: title, exact: true }) })

async function choose(page: Page, within: Locator | Page, label: string, option: string) {
  await within.getByRole("combobox", { name: label, exact: true }).click()
  await page.getByRole("option", { name: option, exact: true }).click()
}

/** Accessible, and nothing wider than the screen. */
async function fits(page: Page) {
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
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
}

/** For the design pass, when a folder is named. */
const picture = async (page: Page, name: string) => {
  if (process.env.OFFLINE_PICTURES) await page.screenshot({ path: `${process.env.OFFLINE_PICTURES}/${name}.png`, fullPage: true })
}

test("a profile's offline settings are saved on their own, and say which devices they do not fit", async ({ page }) => {
  const state = await setup(page)
  await page.goto(`${base}/device-profiles/${profile}/offline-alerts`)
  const settings = panel(page, "Offline detection")
  await expect(settings.getByText("1 of 3 devices have settings of their own")).toBeVisible()
  await expect(settings.getByRole("combobox", { name: "Offline after", exact: true })).toHaveText("Default: Automatic")
  await expect(settings.getByRole("button", { name: "Save offline settings" })).toBeDisabled()
  await fits(page)
  await picture(page, "profile")

  await choose(page, settings, "Offline after", "Set a time")
  await settings.getByRole("button", { name: "Save offline settings" }).click()
  await expect(settings.getByText("Enter 1 minute to 7 days.")).toBeVisible()
  expect(state.saves).toHaveLength(0)
  await settings.getByRole("textbox", { name: "Offline after, how long" }).fill("30")
  await choose(page, settings, "Severity", "Critical")
  await settings.getByRole("button", { name: "Save offline settings" }).click()
  await expect.poll(() => state.saves).toEqual([{ ...nothing, revision: 3, offline_after_seconds: 1800, severity: "critical" }])

  // The intake pump reports every hour: the value that fits it is filled in, not saved.
  const short = panel(page, "Offline after is too short")
  await expect(short.getByRole("link", { name: "Intake pump" })).toBeVisible()
  await picture(page, "profile-too-short")
  await short.getByRole("button", { name: "Fill in 3 h" }).click()
  await expect(settings.getByRole("textbox", { name: "Offline after, how long" })).toHaveValue("3")
  await expect(settings.getByRole("combobox", { name: "Offline after, unit" })).toHaveText("hours")
  expect(state.saves).toHaveLength(1)

  // Somebody else saved meanwhile: the edit is refused and theirs can be loaded.
  state.settings = { ...nothing, offline_after_seconds: 86400 }
  state.revision = 9
  await settings.getByRole("button", { name: "Save offline settings" }).click()
  await expect(settings.getByText(/changed by someone else/)).toBeVisible()
  await settings.getByRole("button", { name: "Load the saved settings" }).click()
  await expect(settings.getByRole("combobox", { name: "Offline after, unit" })).toHaveText("days")
  await expect(short).toHaveCount(0)
  await page.setViewportSize({ width: 375, height: 812 })
  await fits(page)
  await picture(page, "profile-phone")
  expect(state.errors).toEqual([])
})

test("a device has settings of its own, and follows its profile for the rest", async ({ page }) => {
  const state = await setup(page, { profile: { offline_after_seconds: 1800, severity: "critical" } })
  await page.goto(`${base}/devices/${device}/connectivity`)
  const detection = panel(page, "Offline detection")
  await expect(detection.getByText(/It reports about every 1 h and counts as offline after 30 min/)).toBeVisible()
  await picture(page, "device")
  await detection.getByRole("button", { name: "Use 3 h for this device" }).click()
  await expect.poll(() => state.saves).toEqual([{ revision: 0, overrides: { ...nothing, offline_after_seconds: 10800 } }])
  await expect(detection.getByText("3 h (set)")).toBeVisible()
  await expect(detection.getByText("Offline after is too short")).toHaveCount(0)

  await detection.getByRole("button", { name: "Change settings" }).click()
  const sheet = page.getByRole("dialog", { name: "Offline settings" })
  await expect(sheet.getByRole("combobox", { name: "Severity", exact: true })).toHaveText("Same as profile: Critical")
  await choose(page, sheet, "Offline alerts", "Off")
  await choose(page, sheet, "Offline after", "Same as profile: 30 min")
  await fits(page)
  await picture(page, "device-settings")
  await sheet.getByRole("button", { name: "Save settings" }).click()
  await expect(sheet).toHaveCount(0)
  expect(state.saves[1]).toEqual({ revision: 1, overrides: { ...nothing, enabled: false } })
  expect(state.errors).toEqual([])
})

test("a device a data source feeds always connects to report", async ({ page }) => {
  const state = await setup(page, { fed: true })
  await page.setViewportSize({ width: 375, height: 812 })
  await page.goto(`${base}/devices/${device}/connectivity`)
  await panel(page, "Offline detection").getByRole("button", { name: "Change settings" }).click()
  const sheet = page.getByRole("dialog", { name: "Offline settings" })
  await expect(sheet.getByText("A data source feeds this device, so only silence counts.")).toBeVisible()
  await expect(sheet.getByRole("combobox", { name: "Connection", exact: true })).toHaveCount(0)
  await fits(page)
  await picture(page, "device-settings-phone")
  expect(state.errors).toEqual([])
})

test("mutes a device until a time, says so, and ends it early", async ({ page }) => {
  const state = await setup(page)
  await page.goto(`${base}/devices/${device}`)
  await page.getByRole("button", { name: "Device actions" }).click()
  await page.getByRole("menuitem", { name: "Mute offline alerts…" }).click()
  const dialog = page.getByRole("dialog", { name: "Mute offline alerts" })
  await dialog.getByRole("combobox", { name: "For how long" }).click()
  await page.getByRole("option", { name: /^8 hours/ }).click()
  await dialog.getByRole("textbox", { name: "Reason" }).fill("Replacing the seals")
  await fits(page)
  await picture(page, "mute-dialog")
  const before = Date.now()
  await dialog.getByRole("button", { name: "Mute", exact: true }).click()
  await expect(dialog).toHaveCount(0)
  expect(state.asked[0]).toMatchObject({ target_type: "device", target_uuid: device, reason: "Replacing the seals" })
  expect(Math.abs(Date.parse(String(state.asked[0].until)) - before - 8 * 3600_000)).toBeLessThan(60_000)

  const notice = page.getByRole("alert").filter({ hasText: "Offline alerts muted until" })
  await expect(notice).toContainText("Asha: Replacing the seals")
  await picture(page, "device-muted")
  await notice.getByRole("button", { name: "End the mute of Intake pump" }).click()
  await expect(notice).toHaveCount(0)
  expect(state.errors).toEqual([])
})

test("a place is muted until a chosen date by someone who manages devices, and its devices say so", async ({ page }) => {
  const state = await setup(page)
  await page.setViewportSize({ width: 375, height: 812 })
  await page.goto(`${base}/hierarchy/${place}`)
  await page.getByRole("button", { name: "More actions for Pump house" }).click()
  // Managing devices is not managing the hierarchy.
  await expect(page.getByRole("menuitem")).toHaveText(["Mute offline alerts…"])
  await page.getByRole("menuitem").click()
  const dialog = page.getByRole("dialog", { name: "Mute offline alerts" })
  await expect(dialog.getByText(/new offline alerts of every device in this place and everything below it stay hidden/)).toBeVisible()
  await dialog.getByRole("combobox", { name: "For how long" }).click()
  await page.getByRole("option", { name: "Until a date and time" }).click()
  await expect(dialog.getByLabel("Until", { exact: true })).toBeVisible()
  await fits(page)
  await picture(page, "mute-place-phone")
  await dialog.getByRole("button", { name: "Mute", exact: true }).click()
  await expect(page.getByRole("alert").filter({ hasText: "Offline alerts muted until" })).toBeVisible()
  expect(state.asked[0]).toMatchObject({ target_type: "place", target_uuid: place, reason: null })

  await page.goto(`${base}/devices/${device}`)
  const notice = page.getByRole("alert").filter({ hasText: "Offline alerts muted until" })
  await expect(notice.getByRole("link", { name: "Pump house" })).toHaveAttribute("href", `${base}/hierarchy/${place}`)
  await expect(notice.getByRole("button")).toHaveCount(0)
  await fits(page)
  expect(state.errors).toEqual([])
})

const standing = (): Mute[] => [
  { uuid: "f0000000-0000-4000-8000-000000000001", target: { type: "profile", uuid: profile, name: "River pump" }, until: new Date(Date.now() + 3600_000).toISOString(), reason: "Annual service", created_by: { user_id: 7, name: "Asha" }, created_at: ago(60), ended_at: null },
  { uuid: "f0000000-0000-4000-8000-000000000002", target: { type: "place", uuid: place, name: "Pump house" }, until: new Date(Date.now() + 3 * 86400_000).toISOString(), reason: null, created_by: null, created_at: ago(60), ended_at: null },
]

test("Alerts lists what is muted, and the alerts that opened meanwhile on request", async ({ page }) => {
  const state = await setup(page, { mutes: standing() })
  await page.goto(`${base}/alerts`)
  await page.getByRole("button", { name: "2 mutes of offline alerts" }).click()
  const mutes = page.getByRole("list", { name: "Active mutes" })
  await expect(mutes.getByRole("listitem")).toHaveCount(2)
  await expect(mutes.getByRole("link", { name: "River pump" })).toHaveAttribute("href", `${base}/device-profiles/${profile}/offline-alerts`)
  await fits(page)
  await picture(page, "alerts-mutes")
  await mutes.getByRole("button", { name: "End the mute of River pump" }).click()
  await expect(page.getByRole("button", { name: "1 mute of offline alerts" })).toBeVisible()

  await page.getByRole("button", { name: "Filters", exact: true }).click()
  await page.getByRole("checkbox", { name: "Opened while muted" }).click()
  await expect(page).toHaveURL(/muted=1/)
  await expect.poll(() => state.alertQueries.at(-1)?.get("muted") ?? state.alertQueries.at(-2)?.get("muted")).toBe("1")
  await page.keyboard.press("Escape")
  await expect(page.getByRole("group", { name: "Active filters" })).toContainText("Muted: Muted only")
  await page.setViewportSize({ width: 375, height: 812 })
  await fits(page)
  await picture(page, "alerts-mutes-phone")
  expect(state.errors).toEqual([])
})

test("someone who only looks sees the settings and the mutes, without changing them", async ({ page }) => {
  const state = await setup(page, { manage: false, mutes: standing(), profile: { offline_after_seconds: 1800 } })
  await page.goto(`${base}/device-profiles/${profile}/offline-alerts`)
  await expect(page.getByText("You can see these settings but not change them.")).toBeVisible()
  await expect(page.getByText(/Offline alerts muted until/)).toBeVisible()
  await expect(page.getByRole("button", { name: /End the mute|Mute…|Save|Fill in/ })).toHaveCount(0)
  await page.goto(`${base}/devices/${device}/connectivity`)
  await expect(panel(page, "Offline detection").getByText(/counts as offline after 30 min/)).toBeVisible()
  await expect(page.getByRole("button", { name: /Change settings|for this device/ })).toHaveCount(0)
  expect(state.errors).toEqual([])
})
