import AxeBuilder from "@axe-core/playwright"
import { test, expect, type Page } from "@playwright/test"

const organization = "08b842d4-dbe9-44b7-a82f-8409bf31401a"
const northstar = "5d0c1f9e-7a44-4f7e-9d6b-0c1f2a3b4c5d"
const dashboardsPath = `/organizations/${organization}/dashboards`
const homePath = `/organizations/${organization}/home`
const overview = (unacknowledged = 0) => ({
  devices: { active: 3, online: 2, offline: 0, unknown: 1, registered: 0, deactivated: 0, silent: 0 },
  alerts: { active: unacknowledged, active_unacknowledged: unacknowledged, unacknowledged, last_24_hours: unacknowledged, latest_active: [] },
  automations: { applied: 1 },
  discovery: { pending: 0 },
  commands: { uncertain: 0, recent: [] },
})
const acme = {
  uuid: organization,
  name: "Acme",
  slug: "acme",
  capabilities: { devices: { view: true, manage: true, command: true } },
}

async function setup(
  page: Page,
  options: {
    organizations?: (typeof acme)[]
    platformAdministration?: boolean
    superAdmin?: boolean
    unacknowledgedAlerts?: number
  } = {},
) {
  const errors: string[] = []
  let signedIn = true
  page.on("pageerror", (error) => errors.push(error.message))
  page.on("console", (message) => {
    if (
      message.type() === "error" &&
      !message.text().includes("Failed to load resource")
    )
      errors.push(message.text())
  })
  // Asked for when signing out; a development API on this machine would refuse this origin.
  await page.route("**/sanctum/csrf-cookie", (route) => route.fulfill({ status: 204 }))
  await page.route("**/api/**", async (route) => {
    const url = new URL(route.request().url())
    const path = url.pathname
    const json = (data: unknown, status = 200) =>
      route.fulfill({
        status,
        contentType: "application/json",
        body: JSON.stringify(data),
      })
    if (path === "/api/v1/auth/logout") {
      signedIn = false
      return json({})
    }
    if (path === "/api/v1/me")
      return signedIn
        ? json({
            data: {
              id: 1,
              name: "Operator",
              email: "operator@example.test",
              email_verified_at: "2026-01-01",
              is_super_admin: options.superAdmin ?? false,
              capabilities: {
                platform_administration: options.platformAdministration ?? false,
              },
              organizations: options.organizations ?? [acme],
            },
          })
        : json({ message: "Unauthenticated." }, 401)
    if (path.endsWith("/context")) return json({ data: acme })
    if (path.endsWith("/overview")) return json({ data: overview(options.unacknowledgedAlerts) })
    if (path.endsWith("/runtime-status"))
      return json({ data: { state: "operational", live_data: "available", automations: "running", automation_fault: null, since: null, checked_at: "2026-10-09T00:00:00Z" } })
    if (path.endsWith("/dashboards")) return json({ data: [] })
    if (path.endsWith("/devices"))
      return json({
        data: [],
        meta: { current_page: 1, last_page: 1, total: 0 },
      })
    return json({ data: [] })
  })
  return { errors, signIn: () => { signedIn = true } }
}

test("desktop navigation collapses to icon tooltips", async ({ page }) => {
  const { errors } = await setup(page)
  await page.goto(dashboardsPath)
  await page.locator('[data-sidebar="rail"]').click()
  const sidebar = page.locator('[data-slot="sidebar"][data-state]')
  await expect(sidebar).toHaveAttribute("data-state", "collapsed")
  const labels = sidebar
    .getByRole("navigation", { name: "Workspace" })
    .locator('[data-sidebar="menu-button"] > span')
  // Assistant · Home, Dashboards, Alerts · Devices, Gateways, Hierarchy · Automations, Device profiles ·
  // Discovery, Integrations, Connections. Device adapters needs the organization feature;
  // Telemetry viewer and Settings sit in the footer group, outside this navigation.
  await expect(labels).toHaveCount(12)
  for (const label of await labels.all()) {
    await expect(label).toHaveCSS("position", "absolute")
    await expect(label).toHaveCSS("width", "1px")
    await expect(label).toHaveCSS("clip-path", "inset(50%)")
  }
  // One organization: the header keeps its initial and there is nothing to switch to.
  await expect(sidebar.locator('[data-sidebar="header"]').getByText("A", { exact: true })).toBeVisible()
  await expect(sidebar.getByRole("button", { name: /^Organization: / })).toHaveCount(0)
  await page.getByRole("link", { name: "Devices" }).hover()
  await expect(page.getByRole("tooltip", { name: "Devices" })).toBeVisible()
  expect(errors).toEqual([])
})

for (const theme of ["light", "dark"]) {
  test(`${theme} navigation highlights only the current route and restores labels`, async ({ page }) => {
    const { errors } = await setup(page)
    await page.addInitScript((value) => localStorage.setItem("theme", value), theme)
    await page.goto(dashboardsPath)
    const sidebar = page.locator('[data-slot="sidebar"][data-state]')
    const dashboard = sidebar.getByRole("link", { name: "Dashboards", exact: true })
    await expect(sidebar.locator('[data-active]')).toHaveCount(1)
    await expect(dashboard).toHaveAttribute("aria-current", "page")
    await expect(dashboard).toHaveAttribute("data-active", "true")
    const background = await sidebar.locator('[data-slot="sidebar-inner"]').evaluate(el => getComputedStyle(el).backgroundColor)
    expect(background).not.toBe("rgba(0, 0, 0, 0)")
    await page.locator('[data-sidebar="rail"]').click()
    const devices = sidebar.getByRole("link", { name: "Devices", exact: true })
    await devices.click()
    await expect(page).toHaveURL(`/organizations/${organization}/devices`)
    await expect(sidebar.locator('[data-active]')).toHaveCount(1)
    await expect(devices).toHaveAttribute("data-active", "true")
    await expect(devices).toHaveAttribute("aria-current", "page")
    // Move away from the links so hover cannot mask the active background.
    await page.getByRole("main").hover({ position: { x: 300, y: 100 } })
    await expect(dashboard).toHaveCSS("background-color", "rgba(0, 0, 0, 0)")
    expect(await devices.evaluate(el => getComputedStyle(el).backgroundColor)).not.toBe("rgba(0, 0, 0, 0)")
    await page.goBack()
    await expect(dashboard).toHaveAttribute("data-active", "true")
    await page.locator('[data-sidebar="rail"]').click()
    await expect(dashboard.locator("span")).toHaveCSS("position", "static")
    await expect(sidebar).toHaveAttribute("data-state", "expanded")
    expect(errors).toEqual([])
  })
}

test("a phone changes section with its tab bar", async ({ page }) => {
  const { errors } = await setup(page)
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto(dashboardsPath)
  const devices = page.getByRole("navigation", { name: "Main", exact: true }).getByRole("link", { name: "Devices" })
  await devices.click()
  await expect(page).toHaveURL(`/organizations/${organization}/devices`)
  await expect(devices).toHaveAttribute("aria-current", "page")
  expect(
    await page.evaluate(
      () =>
        document.documentElement.scrollWidth <=
        document.documentElement.clientWidth,
    ),
  ).toBe(true)
  expect(errors).toEqual([])
})

test("a phone's menu chooses an organization", async ({ page }) => {
  const { errors } = await setup(page, {
    organizations: [acme, { ...acme, uuid: northstar, name: "Northstar", slug: "northstar" }],
  })
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto("/")
  await expect(page.getByRole("heading", { name: "Choose an organization", level: 1 })).toBeVisible()
  await expect(page).toHaveTitle("Choose an organization · IoT OS")
  await expect(page.getByRole("link", { name: /Northstar/ })).toHaveAttribute("href", `/organizations/${northstar}/home`)
  await page.getByRole("button", { name: "Menu", exact: true }).click()
  await page.getByRole("button", { name: "Choose organization" }).click()
  await page.getByRole("option", { name: "Northstar" }).click()
  await expect(page).toHaveURL(`/organizations/${northstar}/home`)
  expect(errors).toEqual([])
})

test("organization switcher keeps the section and marks the current organization", async ({ page }) => {
  const { errors } = await setup(page, {
    organizations: [acme, { ...acme, uuid: northstar, name: "Northstar", slug: "northstar" }],
  })
  await page.goto(`/organizations/${organization}/devices`)
  await page.getByRole("button", { name: "Organization: Acme" }).click()
  await expect(page.getByRole("option", { name: "Acme" })).toHaveAttribute("data-checked", "true")
  await expect(page.getByRole("option", { name: "Northstar" })).toHaveAttribute("data-checked", "false")
  await page.getByRole("option", { name: "Northstar" }).click()
  await expect(page).toHaveURL(`/organizations/${northstar}/devices`)
  await expect(page.getByRole("button", { name: "Organization: Northstar" })).toBeVisible()
  expect(errors).toEqual([])
})

test("one organization has no switcher", async ({ page }) => {
  const { errors } = await setup(page)
  await page.goto(`/organizations/${organization}/devices`)
  const sidebar = page.locator('[data-slot="sidebar"][data-state]')
  await expect(sidebar.getByRole("navigation", { name: "Workspace" })).toBeVisible()
  await expect(sidebar.getByRole("button", { name: /^Organization: / })).toHaveCount(0)
  expect(errors).toEqual([])
})

test("a super administrator always has the switcher", async ({ page }) => {
  const { errors } = await setup(page, { superAdmin: true })
  await page.goto(`/organizations/${organization}/devices`)
  await page.getByRole("button", { name: "Organization: Acme" }).click()
  await expect(page.getByRole("option", { name: "Acme" })).toHaveAttribute("data-checked", "true")
  expect(errors).toEqual([])
})

test("sign-in lands on home and an unknown workspace lists organizations", async ({ page }) => {
  const { errors } = await setup(page)
  await page.goto("/")
  await expect(page).toHaveURL(homePath)
  await expect(page.getByRole("heading", { name: "Home", level: 1 })).toBeVisible()
  await expect(page.getByText("All clear. Nothing needs attention right now.")).toBeVisible()
  await page.goto("/organizations/unknown/devices")
  await expect(page.getByRole("heading", { name: "Workspace unavailable", level: 1 })).toBeVisible()
  await page.getByRole("link", { name: /Acme/ }).click()
  await expect(page).toHaveURL(homePath)
  expect(errors).toEqual([])
})

test("the last organization is remembered while signed in, and signing out forgets it (spec 033)", async ({ page }) => {
  const { errors, signIn } = await setup(page, {
    organizations: [acme, { ...acme, uuid: northstar, name: "Northstar", slug: "northstar" }],
  })
  await page.goto(`/organizations/${northstar}/devices`)
  // The portal remembers the organization once it has loaded it; leaving earlier would race that.
  await expect
    .poll(() => page.evaluate(() => Object.entries(localStorage).find(([key]) => key.startsWith("iot-os:last-organization:"))?.[1]))
    .toBe(northstar)
  await page.goto("/")
  await expect(page).toHaveURL(`/organizations/${northstar}/home`)
  await page.evaluate(() => localStorage.setItem("iot-skin", "instrument"))
  await page.getByRole("button", { name: "Operator" }).click()
  await page.getByRole("menuitem", { name: "Sign out" }).click()
  await expect(page.getByRole("heading", { name: "Sign in", exact: true })).toBeVisible()
  // Nothing about the person stays in the browser; display choices do (FR-015), and when someone
  // last signed out here, for tabs that hear of it late.
  const kept = await page.evaluate(() => Object.keys(localStorage).sort())
  expect(kept.filter((key) => key.startsWith("iot-os"))).toEqual(["iot-os.signed-out-at"])
  expect(kept).toContain("iot-skin")
  signIn()
  await page.reload()
  await expect(page.getByRole("heading", { name: "Choose an organization" })).toBeVisible()
  expect(errors).toEqual([])
})

test("alert count, integrations and administration follow the session", async ({ page }) => {
  const { errors } = await setup(page, {
    organizations: [{ ...acme, capabilities: { devices: { view: true, manage: false, command: false } } }],
    platformAdministration: true,
    unacknowledgedAlerts: 3,
  })
  await page.goto(dashboardsPath)
  await expect(page.getByRole("link", { name: "Alerts 3 unacknowledged" })).toBeVisible()
  await expect(page.getByRole("link", { name: "Integrations" })).toHaveCount(0)
  await expect(page.getByRole("link", { name: "Discovery" })).toHaveCount(0)
  await expect(page.getByRole("link", { name: "Telemetry viewer" })).toHaveCount(0)
  await page.getByRole("button", { name: "Operator" }).click()
  await expect(page.getByRole("menuitem", { name: "Administration" })).toHaveAttribute("href", /^http/)
  expect(errors).toEqual([])
})

test("user menu changes theme and skin, then signs out", async ({ page }) => {
  const { errors } = await setup(page)
  await page.goto(dashboardsPath)
  await expect(page.locator("html")).toHaveAttribute("data-skin", "forge")
  await page.getByRole("button", { name: "Operator" }).click()
  await expect(page.getByRole("menuitem", { name: "Administration" })).toHaveCount(0)
  await page.getByRole("menuitemradio", { name: "Dark" }).click()
  await expect(page.locator("html")).toHaveClass(/dark/)
  await page.getByRole("button", { name: "Operator" }).click()
  await page.getByRole("menuitemradio", { name: "Flight deck" }).click()
  await expect(page.locator("html")).toHaveAttribute("data-skin", "flight-deck")
  expect(await page.evaluate(() => localStorage.getItem("iot-skin"))).toBe("flight-deck")
  await page.reload()
  await expect(page.locator("html")).toHaveAttribute("data-skin", "flight-deck")
  expect(
    await page.evaluate(() => getComputedStyle(document.body).fontFamily),
  ).toContain("B612")
  await page.getByRole("button", { name: "Operator" }).click()
  await page.getByRole("menuitem", { name: "Sign out" }).click()
  await expect(page.getByRole("heading", { name: "Sign in", exact: true })).toBeVisible()
  expect(errors).toEqual([])
})

test("the Forge skin moves search, alerts, Help and the account menu to the top bar", async ({ page }) => {
  const { errors } = await setup(page, { unacknowledgedAlerts: 3 })
  await page.goto(`/organizations/${organization}/settings/general`)
  const html = page.locator("html")
  const header = page.locator("[data-slot=page-header]")
  await expect(header.getByRole("button", { name: /Search or jump to/ })).toHaveCount(0)
  await page.getByRole("radiogroup", { name: "Skin" }).getByRole("radio", { name: "Forge" }).click()
  await expect(html).toHaveAttribute("data-skin", "forge")

  // The top bar carries them, and the sidebar keeps navigation only.
  const sidebar = page.locator("[data-slot=sidebar-container]")
  await expect(header.getByRole("button", { name: "Assistant" })).toBeVisible()
  await expect(header.getByRole("button", { name: "Help" })).toBeVisible()
  await expect(sidebar.getByRole("button", { name: /Search or jump to|Assistant|Help|Operator/ })).toHaveCount(0)
  await expect(sidebar.getByRole("link", { name: "Alerts 3 unacknowledged" })).toBeVisible()
  await header.getByRole("button", { name: /Search or jump to/ }).click()
  await expect(page.getByRole("dialog", { name: "Search or jump to" })).toBeVisible()
  await page.keyboard.press("Escape")

  // Each theme keeps its own palette, before the first paint too.
  await page.getByRole("radiogroup", { name: "Dark palette" }).getByRole("radio", { name: "Slate" }).click()
  await page.getByRole("radiogroup", { name: "Light palette" }).getByRole("radio", { name: "White" }).click()
  await page.reload()
  await expect(html).toHaveAttribute("data-skin", "forge")
  await expect(html).toHaveAttribute("data-forge-dark", "slate")
  await expect(html).toHaveAttribute("data-forge-light", "white")

  for (const theme of ["Dark", "Light"]) {
    await page.getByRole("radiogroup", { name: "Theme" }).getByRole("radio", { name: theme }).click()
    // Colours fade between themes; axe reads them mid-way otherwise.
    await page.evaluate(() => Promise.allSettled(document.getAnimations().map((animation) => animation.finished)))
    expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])
  }

  // Phones have one row, and their menu holds what the top bar does.
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(header.getByRole("button", { name: /Account/ })).toHaveCount(0)
  await header.getByRole("button", { name: /(^M|, m)enu$/ }).click()
  const menu = page.getByRole("dialog", { name: "Menu" })
  await expect(menu.getByRole("button", { name: "Search or jump to" })).toBeVisible()
  await expect(menu.getByRole("region", { name: "Operator" }).getByRole("button", { name: "Appearance" })).toBeVisible()
  await page.keyboard.press("Escape")

  await page.setViewportSize({ width: 1440, height: 1000 })
  await header.getByRole("button", { name: "Account: Operator" }).click()
  await page.getByRole("menuitemradio", { name: "Console" }).click()
  await expect(html).toHaveAttribute("data-skin", "console")
  await expect(sidebar.getByRole("button", { name: "Operator" })).toBeVisible()
  expect(errors).toEqual([])
})

test("Home hides dashboards from someone who may not open them, and says when they fail to load", async ({ page }) => {
  const closed = { ...acme, capabilities: { ...acme.capabilities, dashboards: { view: false, create: false, manage: false } } }
  await setup(page, { organizations: [closed] })
  await page.goto(homePath)
  await expect(page.getByRole("heading", { name: "Needs attention" })).toBeVisible()
  await expect(page.getByRole("heading", { name: "Dashboards" })).toHaveCount(0)

  const failing = await page.context().newPage()
  await setup(failing)
  await failing.route("**/api/**/dashboards", (route) => route.fulfill({ status: 500, json: { message: "Dashboards are unavailable." } }))
  await failing.goto(homePath)
  await expect(failing.getByText("Dashboards are unavailable.")).toBeVisible()
})

test("session recovery offers sign out", async ({ page }) => {
  const { errors } = await setup(page)
  await page.goto(dashboardsPath)
  await expect(page.getByRole("link", { name: "Dashboards", exact: true })).toBeVisible()
  await page.evaluate(() => window.dispatchEvent(new Event("iot-session-expired")))
  const dialog = page.getByRole("dialog", { name: "Restore your session" })
  await dialog.getByRole("button", { name: "Sign out" }).click()
  await expect(page.getByRole("heading", { name: "Sign in", exact: true })).toBeVisible()
  await expect(dialog).toHaveCount(0)
  expect(errors).toEqual([])
})

test("⌘K jumps to a page and Settings holds general and appearance options", async ({ page }) => {
  const { errors } = await setup(page)
  await page.goto(dashboardsPath)
  // The shortcut listens once the organization has loaded, as the search button does.
  await expect(page.getByRole("button", { name: /Search or jump to/ })).toBeVisible()
  await page.keyboard.press("ControlOrMeta+k")
  const palette = page.getByRole("dialog", { name: "Search or jump to" })
  await expect(palette).toBeVisible()
  // Only labels and keywords match: the "Go to" heading's letters must not pull in every page.
  await palette.getByRole("combobox", { name: "Search or jump to" }).fill("gps")
  await expect(palette.getByRole("option", { name: "Device profiles" })).toHaveCount(0)
  await palette.getByRole("combobox", { name: "Search or jump to" }).fill("connec")
  await expect(palette.getByRole("option", { name: "Connections" })).toBeVisible()
  await page.keyboard.press("Enter")
  await expect(page).toHaveURL(`/organizations/${organization}/connections`)
  await expect(palette).toHaveCount(0)

  // The sidebar button opens the same palette; Settings lives at the foot of the sidebar.
  await page.getByRole("button", { name: /Search or jump to/ }).click()
  await expect(palette).toBeVisible()
  await page.keyboard.press("Escape")
  await page.getByRole("link", { name: "Settings", exact: true }).click()
  await expect(page).toHaveURL(`/organizations/${organization}/settings/general`)
  await expect(page.getByRole("navigation", { name: "Settings sections" })).toBeVisible()
  await expect(page.getByRole("radiogroup", { name: "Skin" })).toBeVisible()
  await page.getByRole("radiogroup", { name: "Skin" }).getByRole("radio", { name: "Instrument" }).click()
  await expect(page.locator("html")).toHaveAttribute("data-skin", "instrument")
  expect(errors).toEqual([])
})

test("⌘K selects the top result again when device matches arrive", async ({ page }) => {
  const { errors } = await setup(page)
  await page.route(/\/dashboards(\?|$)/, (route) =>
    route.fulfill({ json: { data: [{ uuid: "dash-gps", name: "GPS and geofence demo", folder: null, tags: [] }] } }),
  )
  await page.route(/\/devices\?search=/, async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 300))
    await route.fulfill({
      json: {
        data: [{ uuid: "dev-gps", name: "GPS Demo Tracker", code: "gps-demo-tracker" }],
        meta: { current_page: 1, last_page: 1, total: 1 },
      },
    })
  })
  await page.goto(`/organizations/${organization}/settings/general`)
  await expect(page.getByRole("button", { name: /Search or jump to/ })).toBeVisible()
  await page.keyboard.press("ControlOrMeta+k")
  const palette = page.getByRole("dialog", { name: "Search or jump to" })
  await expect(palette).toBeVisible()
  await palette.getByRole("combobox", { name: "Search or jump to" }).fill("gps")
  // The dashboard matches first; the device arrives later, sorts above it and takes the selection.
  await expect(palette.getByRole("option", { name: /GPS Demo Tracker/ })).toHaveAttribute("aria-selected", "true")
  await expect(palette.getByRole("option", { name: /GPS and geofence demo/ })).toHaveAttribute("aria-selected", "false")
  expect(errors).toEqual([])
  await page.keyboard.press("Enter")
  await expect(page).toHaveURL(`/organizations/${organization}/devices/dev-gps`)
})

test("a stale page chunk reloads once, then offers the new version", async ({ page }) => {
  await setup(page)
  let documents = 0
  page.on("request", (request) => {
    if (request.resourceType() === "document") documents++
  })
  // As after a deploy: the old build's chunk is gone.
  await page.route(/\/assets\/TelemetryViewer-[^/]+\.js$/, (route) => route.abort())
  await page.goto(`/organizations/${organization}/telemetry`)
  await expect.poll(() => documents).toBe(2)
  const stale = page.getByRole("alert").filter({ hasText: "A new version is available" })
  await expect(stale).toBeVisible()
  await expect(page.getByRole("link", { name: "Devices", exact: true })).toBeVisible()
  // A second failure straight after the reload shows the state instead of looping.
  await page.waitForTimeout(1000)
  expect(documents).toBe(2)
})

test("a page that fails to render keeps the navigation and recovers on leaving it", async ({ page }) => {
  await setup(page)
  let documents = 0
  page.on("request", (request) => {
    if (request.resourceType() === "document") documents++
  })
  await page.route(/\/assets\/TelemetryViewer-[^/]+\.js$/, (route) =>
    route.fulfill({ contentType: "text/javascript", body: 'throw new Error("Telemetry viewer failed to start")' }),
  )
  await page.goto(`/organizations/${organization}/telemetry`)
  const problem = page.getByRole("alert").filter({ hasText: "This page hit a problem" })
  await expect(problem).toBeVisible()
  await problem.getByText("Technical details").click()
  await expect(problem.getByText("Telemetry viewer failed to start")).toBeVisible()
  // The top bar stays, so search, Help and signing out never depend on the page working.
  const header = page.locator("[data-slot=page-header]")
  await expect(header.getByRole("heading", { name: "Something went wrong" })).toBeVisible()
  await expect(header.getByRole("button", { name: "Help" })).toBeVisible()
  await expect(header.getByRole("button", { name: "Account: Operator" })).toBeVisible()
  await page.getByRole("link", { name: "Dashboards", exact: true }).click()
  await expect(page).toHaveURL(dashboardsPath)
  await expect(problem).toHaveCount(0)
  // A chunk that loaded and threw is a bug, so it never triggers the stale-build reload.
  expect(documents).toBe(1)
})

test("links to something that is gone keep the top bar and a way back", async ({ page }) => {
  await setup(page)
  const gone = "00000000-0000-4000-8000-000000000000"
  await page.route(new RegExp(`/api/.*/(device-adapters|entities)/${gone}$`), (route) => route.fulfill({ status: 404, json: { message: "Not found." } }))
  const header = page.locator("[data-slot=page-header]")
  for (const [path, title, back] of [
    [`device-adapters/${gone}`, "Device adapter", "Back to Device adapters"],
    [`hierarchy/${gone}`, "Entity", "Back to Hierarchy"],
  ]) {
    await page.goto(`/organizations/${organization}/${path}`)
    await expect(header.getByRole("heading", { level: 1 })).toHaveText(title)
    await expect(header.getByRole("link", { name: back })).toBeVisible()
    await expect(header.getByRole("button", { name: "Account: Operator" })).toBeVisible()
  }
  await page.goto(`/organizations/${organization}/settings/nothing-here`)
  await expect(page).toHaveURL(`/organizations/${organization}/settings/general`)
})

test("Home offers to create a dashboard only to someone who may", async ({ page }) => {
  const viewer = { ...acme, capabilities: { ...acme.capabilities, dashboards: { view: true, create: false, manage: false } } }
  const organizations = [viewer]
  const { errors } = await setup(page, { organizations })
  await page.goto(homePath)
  await expect(page.getByText("No dashboards yet.")).toBeVisible()
  await expect(page.getByRole("link", { name: "Create one" })).toHaveCount(0)

  organizations[0] = { ...acme, capabilities: { ...acme.capabilities, dashboards: { view: true, create: true, manage: false } } } as typeof viewer
  await page.reload()
  await expect(page.getByRole("link", { name: "Create one" })).toBeVisible()
  expect(errors).toEqual([])
})
