import { test, expect, type BrowserContext, type Page, type Route } from "@playwright/test"

/** One browser, one session: tabs hear a sign-in or sign-out made in another, against a mocked API. */
const organization = "08b842d4-dbe9-44b7-a82f-8409bf31401a"
const person = (id: number, name: string, org: string) => ({
  id,
  name,
  email: `${name.toLowerCase()}@example.test`,
  email_verified_at: "2026-01-01",
  capabilities: { platform_administration: false },
  organizations: [{ uuid: organization, name: org, slug: "acme", capabilities: { devices: { view: true, manage: true, command: true } } }],
})
type Person = ReturnType<typeof person> & { impersonation?: unknown }
const first = person(1, "First", "First workspace")
const second = person(2, "Second", "Second workspace")
const overview = {
  devices: { active: 0, online: 0, offline: 0, unknown: 0, registered: 0, deactivated: 0, silent: 0 },
  alerts: { active: 0, active_unacknowledged: 0, unacknowledged: 0, last_24_hours: 0, latest_active: [] },
  automations: { applied: 0 },
  discovery: { pending: 0 },
  commands: { uncertain: 0, recent: [] },
}
const home = `/organizations/${organization}/home`
const pageOf = (page: Page, who: Person) => page.getByText(`What needs attention in ${who.organizations[0].name}`)

/** The session is the browser's: every page of the context shares `session.person`. */
async function setup(context: BrowserContext, signedIn: Person | null) {
  // `refused`: this address refuses the account. `held`: the second person's counts do not answer yet.
  // `stale`: the dashboards still answer as to nobody.
  const session = { person: signedIn, refused: false, held: undefined as Promise<void> | undefined, stale: false }
  await context.route("**/sanctum/csrf-cookie", (route) => route.fulfill({ status: 204 }))
  await context.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname
    const json = (data: unknown, status = 200) =>
      route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) })
    if (path === "/api/v1/auth/login") {
      session.person = route.request().postDataJSON().email === first.email ? first : second
      session.stale = false
      return json({ data: session.person })
    }
    if (path === "/api/v1/auth/logout") {
      session.person = null
      return route.fulfill({ status: 204 })
    }
    if (!session.person) return json({ message: "Unauthenticated." }, 401)
    if (path === "/api/v1/me")
      return session.refused ? json({ message: "Not available here.", code: "not_available_here" }, 403) : json({ data: session.person })
    if (path.endsWith("/context")) return json({ data: session.person.organizations[0] })
    if (path.endsWith("/overview")) {
      // Each person's counts differ: the first has 41 active devices, the second 82.
      const active = session.person.id * 41
      if (session.person.id === second.id) await session.held
      return json({ data: { ...overview, devices: { ...overview.devices, active } } })
    }
    if (path.endsWith("/dashboards")) return session.stale ? json({ message: "Unauthenticated." }, 401) : json({ data: [] })
    if (path.endsWith("/runtime-status"))
      return json({ data: { state: "operational", live_data: "available", automations: "running", automation_fault: null, since: null, checked_at: "2026-10-09T00:00:00Z" } })
    return json({ data: [], meta: { current_page: 1, last_page: 1, total: 0 } })
  })
  return session
}

async function open(page: Page, who: Person) {
  await page.goto(home)
  await expect(pageOf(page, who)).toBeVisible()
}

test("someone else signing in from another tab replaces this tab's page", async ({ context, page }) => {
  const session = await setup(context, first)
  await open(page, first)
  // The first person's session ends, and the second signs in in another tab.
  session.person = null
  const other = await context.newPage()
  await other.goto("/")
  await other.getByLabel("Email address").fill(second.email)
  await other.getByLabel("Password").fill("correct-horse")
  await other.getByRole("button", { name: "Sign in", exact: true }).click()

  await expect(pageOf(page, second)).toBeVisible()
  await expect(page.getByText(first.organizations[0].name)).toHaveCount(0)
})

test("someone else signing in while an app waits for approval stays on that page", async ({ context, page }) => {
  const session = await setup(context, first)
  await context.route("**/api/v1/sign-in-authorizations/current", (route) =>
    route.fulfill({ status: 404, contentType: "application/json", body: JSON.stringify({ message: "Not found." }) }),
  )
  await page.goto("/authorize?waiting=1")
  await expect(page.getByText("No sign-in is waiting")).toBeVisible()
  await page.evaluate(() => Object.assign(window, { loadedForFirst: true }))
  session.person = null
  const other = await context.newPage()
  await other.goto("/")
  await other.getByLabel("Email address").fill(second.email)
  await other.getByLabel("Password").fill("correct-horse")
  await other.getByRole("button", { name: "Sign in", exact: true }).click()

  // A fresh page for the second person, at the same address.
  await page.waitForFunction(() => !("loadedForFirst" in window))
  await expect(page.getByText("No sign-in is waiting")).toBeVisible()
  await expect(page).toHaveURL(/\/authorize\?waiting=1$/)
})

test("signing out in another tab shows sign-in here, with nothing left behind it", async ({ context, page }) => {
  await setup(context, first)
  await open(page, first)
  const other = await context.newPage()
  await open(other, first)
  await other.getByRole("button", { name: /First/ }).first().click()
  await other.getByRole("menuitem", { name: "Sign out" }).click()

  await expect(page.getByRole("heading", { name: "Sign in", exact: true })).toBeVisible()
  await expect(page.getByRole("dialog", { name: "Restore your session" })).toHaveCount(0)
  await expect(page.getByText(first.organizations[0].name)).toHaveCount(0)
})

test("coming back to a tab reads who is signed in, however the session changed", async ({ context, page }) => {
  const session = await setup(context, first)
  await open(page, first)
  // Signed in from the admin app, which this tab cannot hear.
  session.person = second
  await page.evaluate(() => window.dispatchEvent(new Event("visibilitychange")))
  await expect(pageOf(page, second)).toBeVisible()
})

test("impersonating, a refused request elsewhere does not ask for the person's password", async ({ context, page }) => {
  await setup(context, { ...first, impersonation: { impersonator: { id: 9, name: "Administrator" }, started_at: "2026-10-09T00:00:00Z" } })
  await open(page, first)
  await page.evaluate(() => window.dispatchEvent(new Event("iot-session-expired")))
  await expect(page.getByText("You are impersonating First")).toBeVisible()
  await expect(page.getByRole("dialog", { name: "Restore your session" })).toHaveCount(0)
})

test("impersonating, a session that did end shows sign-in", async ({ context, page }) => {
  const session = await setup(context, { ...first, impersonation: { impersonator: { id: 9, name: "Administrator" }, started_at: "2026-10-09T00:00:00Z" } })
  await open(page, first)
  session.person = null
  await page.evaluate(() => window.dispatchEvent(new Event("iot-session-expired")))
  await expect(page.getByRole("heading", { name: "Sign in", exact: true })).toBeVisible()
})

async function signIn(page: Page, who: Person) {
  await page.getByLabel("Email address").fill(who.email)
  await page.getByLabel("Password").fill("correct-horse")
  await page.getByRole("button", { name: "Sign in", exact: true }).click()
}

const recovery = (page: Page) => page.getByRole("dialog", { name: "Restore your session" })
const expire = (page: Page) => page.evaluate(() => window.dispatchEvent(new Event("iot-session-expired")))
const signInHeading = (page: Page) => page.getByRole("heading", { name: "Sign in", exact: true })
const remembered = (page: Page) => page.evaluate(() => window.localStorage.getItem("iot-os:last-organization:1"))

const impersonated = { ...first, impersonation: { impersonator: { id: 9, name: "Administrator" }, started_at: "2026-10-09T00:00:00Z" } }
const replaced: Array<{ how: string; start: Person; end: (page: Page, session: { person: Person | null; refused: boolean }) => Promise<void> }> = [
  {
    how: "an impersonation that ended",
    start: impersonated,
    end: async (page, session) => {
      session.person = null
      await expire(page)
    },
  },
  {
    how: "an address that refuses the account",
    start: first,
    end: async (page, session) => {
      session.refused = true
      await page.evaluate(() => window.dispatchEvent(new Event("visibilitychange")))
    },
  },
]

for (const { how, start, end } of replaced) {
  test(`sign-in shown for ${how} keeps nothing for whoever signs in next`, async ({ context, page }) => {
    const session = await setup(context, start)
    await open(page, first)
    await expect(page.getByText("41", { exact: true })).toBeVisible()
    await end(page, session)
    await expect(signInHeading(page)).toBeVisible()
    await expect.poll(() => remembered(page)).toBeNull()
    await page.evaluate(() => Object.assign(window, { sameDocument: true }))

    session.person = null
    session.refused = false
    session.held = new Promise<void>(() => {})
    const other = await context.newPage()
    await other.goto("/")
    await signIn(other, second)

    // Their own page, loaded afresh, with nothing of the first person's while theirs is on its way.
    await expect(pageOf(page, second)).toBeVisible()
    await expect(page.getByText("41", { exact: true })).toHaveCount(0)
    expect(await page.evaluate(() => "sameDocument" in window)).toBe(false)
  })
}

test("restoring the session in one tab closes the dialog in the others and loads what failed", async ({ context, page }) => {
  const session = await setup(context, first)
  await open(page, first)
  const other = await context.newPage()
  await open(other, first)
  // The session ends: a refused read in one tab, any refused request in the other.
  session.stale = true
  await other.goto(`/organizations/${organization}/dashboards`)
  await expect(recovery(other)).toBeVisible()
  await expire(page)

  await recovery(page).getByLabel("Session password").fill("correct-horse")
  await recovery(page).getByRole("button", { name: "Restore session" }).click()
  await expect(recovery(page)).toBeHidden()

  await expect(recovery(other)).toBeHidden()
  await expect(other.getByText("Unauthenticated.")).toHaveCount(0)
})

test("a request of the ended session that answers late does not ask for the password again", async ({ context, page }) => {
  await setup(context, first)
  let late: Route | undefined
  await page.route("**/api/**/dashboards", (route) => {
    if (late) return route.fallback()
    late = route
  })
  await open(page, first)
  await expect.poll(() => late !== undefined).toBe(true)
  await expire(page)
  await recovery(page).getByLabel("Session password").fill("correct-horse")
  await recovery(page).getByRole("button", { name: "Restore session" }).click()
  await expect(recovery(page)).toBeHidden()

  await late!.fulfill({ status: 401, json: { message: "Unauthenticated." } })
  // Sent again with the new session, so its card fills and nothing is asked.
  await expect(page.getByText("No dashboards yet.")).toBeVisible()
  await expect(recovery(page)).toHaveCount(0)
})

/** What the other tab shows stays on the page only if nothing reloaded or cleared it. */
async function mark(page: Page) {
  await pageOf(page, first).evaluate((element) => element.setAttribute("data-mark", "kept"))
  return async () => {
    await page.waitForTimeout(1000)
    await expect(pageOf(page, first)).toHaveAttribute("data-mark", "kept")
  }
}

async function refusedSignOut(page: Page) {
  await page.route("**/api/v1/auth/logout", (route) => route.fulfill({ status: 503, json: { message: "Try later." } }))
}

/** What the portal keeps here for the person: signing out removes it, and nothing else may. */
const keep = (page: Page) => page.evaluate(() => window.localStorage.setItem("iot-os.push-device", "kept"))
const kept = (page: Page) =>
  page.evaluate(() => ["iot-os.push-device", "iot-os:last-organization:1", "iot-os.selected-organization"].filter((key) => window.localStorage.getItem(key) !== null).length)

test("a tab that had not noticed the session end does not ask once it is restored in another", async ({ context, page }) => {
  await setup(context, first)
  let late: Route | undefined
  await page.route("**/api/**/dashboards", (route) => {
    if (late) return route.fallback()
    late = route
  })
  await open(page, first)
  await expect.poll(() => late !== undefined).toBe(true)
  const other = await context.newPage()
  await open(other, first)
  await expire(other)
  const read = page.waitForResponse("**/api/v1/me")
  await recovery(other).getByLabel("Session password").fill("correct-horse")
  await recovery(other).getByRole("button", { name: "Restore session" }).click()
  await expect(recovery(other)).toBeHidden()
  await read

  // Sent while the session was over, refused only now.
  await late!.fulfill({ status: 401, json: { message: "Unauthenticated." } })
  await expect(page.getByText("No dashboards yet.")).toBeVisible()
  await expect(recovery(page)).toHaveCount(0)
})

test("Back to a page the browser kept from before leaving impersonation loads the administrator's", async ({ context, page }) => {
  const session = await setup(context, { ...first, impersonation: { impersonator: { id: 9, name: "Administrator" }, started_at: "2026-10-09T00:00:00Z" } })
  await context.route("**/api/v1/auth/impersonation", (route) => {
    session.person = second
    return route.fulfill({ json: { data: { return_url: "/left" } } })
  })
  // An answer without a page: this one stays in memory, as the back/forward cache keeps it.
  await context.route("**/left", (route) => route.fulfill({ status: 204 }))
  await open(page, first)
  const gone = page.waitForRequest("**/left")
  await page.getByRole("button", { name: "Leave impersonation" }).click()
  await gone
  await page.evaluate(() => {
    window.dispatchEvent(new Event("visibilitychange"))
    window.dispatchEvent(new PageTransitionEvent("pageshow", { persisted: true }))
  })
  await expect(pageOf(page, second)).toBeVisible()
})

test("a sign-out the server refused leaves the other tabs alone", async ({ context, page }) => {
  await setup(context, first)
  await open(page, first)
  const other = await context.newPage()
  await open(other, first)
  const untouched = await mark(other)
  await refusedSignOut(page)
  await expire(page)
  await keep(page)
  await recovery(page).getByRole("button", { name: "Sign out" }).click()
  // Still signed in as far as anyone knows: it says so, and nothing kept here is gone.
  await expect(recovery(page).getByText("Try later.")).toBeVisible()
  await untouched()
  expect(await kept(page)).toBe(3)

  await page.unroute("**/api/v1/auth/logout")
  await recovery(page).getByRole("button", { name: "Sign out" }).click()
  await expect(signInHeading(page)).toBeVisible()
  expect(await kept(page)).toBe(0)
})

test("a sign-out refused on the setup page leaves the other tabs alone", async ({ context, page }) => {
  await setup(context, first)
  const other = await context.newPage()
  await open(other, first)
  const untouched = await mark(other)
  await page.route("**/api/v1/me", (route) => route.fulfill({ json: { data: { ...first, two_step_setup_required: true } } }))
  await page.route("**/api/v1/me/security", (route) => route.fulfill({ status: 500, json: { message: "No settings." } }))
  await refusedSignOut(page)
  await page.goto(home)
  await keep(page)
  await page.getByRole("button", { name: "Sign out" }).click()
  await expect(page.getByText("Try later.")).toBeVisible()
  await expect(page.getByRole("button", { name: "Sign out" })).toBeEnabled()
  await untouched()
  expect(await kept(page)).toBe(3)

  // The next try is accepted.
  await page.unroute("**/api/v1/auth/logout")
  await page.unroute("**/api/v1/me")
  await page.getByRole("button", { name: "Sign out" }).click()
  await expect(signInHeading(page)).toBeVisible()
  expect(await kept(page)).toBe(0)
})

/** What this tab hears once it wakes: another tab signed out a minute ago. */
const hearLate = (page: Page) =>
  page.evaluate(() => {
    window.localStorage.setItem("iot-os.signed-out-at", String(Date.now() - 60_000))
    new BroadcastChannel("iot-os.session").postMessage("signed-out")
  })

test("a sign-out heard late, after signing in again, clears nothing", async ({ context, page }) => {
  await setup(context, first)
  await open(page, first)
  const untouched = await mark(page)
  await keep(page)
  await hearLate(page)
  await untouched()
  expect(await kept(page)).toBe(3)
})

test("a sign-out heard late clears the page when the API does not say who is signed in", async ({ context, page }) => {
  await setup(context, first)
  await open(page, first)
  await page.route("**/api/v1/me", () => {})
  await hearLate(page)
  await expect(pageOf(page, first)).toHaveCount(0)
})

test("a sign-out heard late, with someone else signed in, never brings this page back", async ({ context, page }) => {
  const session = await setup(context, first)
  await open(page, first)
  // It answers once, then the server is busy.
  let asked = 0
  await page.route("**/api/v1/me", (route) => (asked++ ? route.fulfill({ status: 503, json: { message: "Try later." } }) : route.fallback()))
  session.person = second
  await hearLate(page)
  await expect(pageOf(page, first)).toHaveCount(0)
  await expect(page.getByRole("button", { name: "Retry connection" })).toBeVisible()
  await expect(page.getByText(first.organizations[0].name)).toHaveCount(0)
})

test("an answer that is out of date by the time it comes does not bring a signed-out page back", async ({ context, page }) => {
  await setup(context, first)
  await open(page, first)
  let release = () => {}
  const held = new Promise<void>((resolve) => (release = resolve))
  await page.route("**/api/v1/me", async (route) => {
    await held
    await route.fulfill({ json: { data: first } })
  }, { times: 1 })
  await hearLate(page)
  // The person signs out here before the API has said who is signed in.
  await page.getByRole("button", { name: /First/ }).first().click()
  await page.getByRole("menuitem", { name: "Sign out" }).click()
  await expect(signInHeading(page)).toBeVisible()
  release()
  await page.waitForTimeout(500)
  await expect(signInHeading(page)).toBeVisible()
  await expect(page.getByText(first.email)).toHaveCount(0)
})

test("signing out in another tab clears this page before the API says who is signed in", async ({ context, page }) => {
  await setup(context, first)
  await open(page, first)
  // An open dialog is the person's too.
  await page.keyboard.press("ControlOrMeta+k")
  const palette = page.getByRole("dialog").getByRole("combobox")
  await palette.fill("Pump of the first person")
  let release = () => {}
  const held = new Promise<void>((resolve) => (release = resolve))
  await page.route("**/api/v1/me", async (route) => {
    await held
    await route.fallback()
  })
  const other = await context.newPage()
  await open(other, first)
  await other.getByRole("button", { name: /First/ }).first().click()
  await other.getByRole("menuitem", { name: "Sign out" }).click()
  await expect(signInHeading(other)).toBeVisible()

  await expect(pageOf(page, first)).toHaveCount(0)
  await expect(palette).toHaveCount(0)
  release()
  await expect(signInHeading(page)).toBeVisible()
  await expect(page.getByText(first.organizations[0].name)).toHaveCount(0)
})
