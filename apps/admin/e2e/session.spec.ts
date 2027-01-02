import { expect, test, type Page, type Route } from "@playwright/test"

// The admin app's session: signing out, and a session that ended elsewhere.

const admin = {
  id: 1,
  name: "Platform Super Admin",
  email: "super-admin@example.test",
  email_verified_at: "2026-08-24T00:00:00.000000Z",
  is_super_admin: true,
  capabilities: { platform_administration: true, manage_organizations: true, manage_assistant: false, manage_tickets: false },
  organizations: [],
}

async function mockApi(page: Page) {
  const state = { signedIn: true, expiresOnSave: false, logoutStatus: 204, twoStep: false, signsInAs: admin, created: [] as string[] }
  await page.route("**/sanctum/csrf-cookie", (route) => route.fulfill({ status: 204 }))
  await page.route("**/api/v1/**", async (route) => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    const unauthenticated = () => route.fulfill({ status: 401, json: { message: "Unauthenticated." } })
    if (path === "/api/v1/auth/logout") {
      if (state.logoutStatus !== 204) return route.fulfill({ status: state.logoutStatus, json: { message: "Server Error" } })
      state.signedIn = false
      return route.fulfill({ status: 204 })
    }
    if (path === "/api/v1/auth/login") {
      if (state.twoStep) return route.fulfill({ status: 202, json: { two_step_required: true, expires_in: 300, methods: ["code"] } })
      state.signedIn = true
      return route.fulfill({ json: { data: state.signsInAs } })
    }
    if (path === "/api/v1/auth/two-step") {
      state.signedIn = true
      return route.fulfill({ json: { data: state.signsInAs } })
    }
    if (state.expiresOnSave && path === "/api/v1/admin/organizations" && request.method() === "POST") {
      state.expiresOnSave = false
      state.signedIn = false
    }
    if (!state.signedIn) return unauthenticated()
    if (path === "/api/v1/me") return route.fulfill({ json: { data: state.signsInAs } })
    if (path === "/api/v1/admin/organizations" && request.method() === "POST") {
      const { name, slug } = request.postDataJSON() as { name: string; slug: string }
      state.created.push(name)
      return route.fulfill({ status: 201, json: { data: { uuid: "33333333-3333-4333-8333-333333333333", name, slug } } })
    }
    const data = path === "/api/v1/admin/users"
      ? [{ id: 5, name: "Acme Member", email: "member@example.test", is_super_admin: false, platform_roles: [], organizations: [] }]
      : []
    return route.fulfill({ json: { data, links: {}, meta: { current_page: 1, last_page: 1, per_page: 25, total: data.length } } })
  })
  return state
}

async function signOut(page: Page) {
  await page.getByRole("button", { name: admin.name }).click()
  await page.getByRole("menuitem", { name: "Sign out" }).click()
}

test("a sign-out the server did not carry out keeps the person signed in and says so", async ({ page }) => {
  const errors: string[] = []
  page.on("pageerror", (error) => errors.push(error.message))
  const state = await mockApi(page)
  state.logoutStatus = 500
  await page.goto("/organizations")

  await signOut(page)
  await expect(page.getByText("Could not sign out. You are still signed in.")).toBeVisible()
  await expect(page.getByRole("heading", { name: "Organizations" })).toBeVisible()
  await expect(page.getByRole("button", { name: "Sign in", exact: true })).toHaveCount(0)

  // It can be tried again.
  state.logoutStatus = 204
  await signOut(page)
  await expect(page.getByRole("button", { name: "Sign in", exact: true })).toBeVisible()
  expect(errors).toEqual([])
})

for (const [what, answer] of [
  ["answers with a server error", (route: Route) => route.fulfill({ status: 503, json: { message: "Service Unavailable" } })],
  ["cannot be reached", (route: Route) => route.abort("connectionrefused")],
] as const) {
  test(`opening admin while the API ${what} offers to try again, not to sign in`, async ({ page }) => {
    await mockApi(page)
    let down = true
    await page.route("**/api/v1/me", (route) => (down ? answer(route) : route.fallback()))
    await page.goto("/organizations")

    await expect(page.getByRole("alert")).toContainText("Could not load administration")
    await expect(page.getByRole("button", { name: "Sign in", exact: true })).toHaveCount(0)
    // Still down: it says so again.
    await page.getByRole("button", { name: "Try again" }).click()
    await expect(page.getByRole("alert")).toContainText("Could not load administration")

    down = false
    await page.getByRole("button", { name: "Try again" }).click()
    await expect(page.getByRole("heading", { name: "Organizations" })).toBeVisible()
  })
}

for (const status of [401, 419]) {
  test(`opening admin signed out (${status}) shows the sign-in page`, async ({ page }) => {
    await mockApi(page)
    await page.route("**/api/v1/me", (route) => route.fulfill({ status, json: { message: "Unauthenticated." } }))
    await page.goto("/organizations")
    await expect(page.getByRole("button", { name: "Sign in", exact: true })).toBeVisible()
  })
}

test("signing out of a session that has already ended shows the sign-in page", async ({ page }) => {
  const state = await mockApi(page)
  await page.goto("/organizations")
  await expect(page.getByRole("heading", { name: "Organizations" })).toBeVisible()

  state.logoutStatus = 401
  await signOut(page)
  await expect(page.getByRole("button", { name: "Sign in", exact: true })).toBeVisible()
})

/** The sign-in dialog shown over the page when its session has ended. */
const recovery = (page: Page) => page.getByRole("dialog", { name: "Restore your session" })

async function restore(page: Page) {
  await recovery(page).getByLabel("Password").fill("password")
  await recovery(page).getByRole("button", { name: "Restore session" }).click()
}

/** Types a name in the New organization dialog, ends the session, and saves. */
async function typeThenExpire(page: Page, state: Awaited<ReturnType<typeof mockApi>>) {
  await page.goto("/organizations")
  await page.getByRole("button", { name: "New organization" }).click()
  await page.getByRole("textbox", { name: "Name", exact: true }).fill("Cedar Processing")
  state.expiresOnSave = true
  await page.getByRole("button", { name: "Create organization" }).click()
  await expect(recovery(page)).toBeVisible()
}

test("typed input survives an expired session, and the change is saved after signing in again", async ({ page }) => {
  const state = await mockApi(page)
  await typeThenExpire(page, state)

  // Escape does not dismiss the dialog. Press it once the form underneath is covered.
  await expect(page.getByRole("dialog", { name: "New organization", includeHidden: true })).toHaveCSS("pointer-events", "none")
  await page.keyboard.press("Escape")
  await expect(recovery(page)).toBeVisible()
  await expect(page.getByRole("alertdialog")).toHaveCount(0)
  await restore(page)

  await expect(recovery(page)).toHaveCount(0)
  await expect(page.getByRole("textbox", { name: "Name", exact: true })).toHaveValue("Cedar Processing")
  // The refused change is not repeated by itself.
  expect(state.created).toEqual([])
  await page.getByRole("button", { name: "Create organization" }).click()
  await expect(page.getByText("Cedar Processing created")).toBeVisible()
  expect(state.created).toEqual(["Cedar Processing"])
})

test("a page whose read was refused loads once the person is signed in again", async ({ page }) => {
  const state = await mockApi(page)
  await page.goto("/organizations")
  // The page's own read has been answered, so the one refused below is the Users page's.
  await expect(page.getByText("No organizations yet")).toBeVisible()

  state.signedIn = false
  await page.getByRole("link", { name: "Users" }).click()
  await expect(recovery(page)).toBeVisible()
  await restore(page)

  await expect(page.getByRole("cell", { name: "member@example.test" })).toBeVisible()
  await expect(page.getByText("Could not load this directory")).toHaveCount(0)
})

test("signing in again asks for the two-step code and keeps the typed input", async ({ page }) => {
  const state = await mockApi(page)
  state.twoStep = true
  await typeThenExpire(page, state)
  await restore(page)

  await expect(page.getByRole("heading", { name: "Enter your code" })).toBeVisible()
  await page.getByLabel("Code from your authenticator app").fill("123456")

  await expect(page.getByRole("dialog", { name: "Enter your code" })).toHaveCount(0)
  await expect(page.getByRole("textbox", { name: "Name", exact: true })).toHaveValue("Cedar Processing")
})

test("another person signing in does not see the page that was open", async ({ page }) => {
  const state = await mockApi(page)
  state.twoStep = true
  await typeThenExpire(page, state)
  await restore(page)

  // A passkey or a code that belongs to someone else.
  state.signsInAs = { ...admin, id: 2, name: "Second Administrator", email: "second@example.test" }
  await page.getByLabel("Code from your authenticator app").fill("123456")

  await expect(page.getByRole("button", { name: "Second Administrator" })).toBeVisible()
  await expect(page.getByRole("dialog")).toHaveCount(0)
  await page.getByRole("button", { name: "New organization" }).click()
  await expect(page.getByRole("textbox", { name: "Name", exact: true })).toHaveValue("")
})

test("signing out from the dialog leaves the page", async ({ page }) => {
  const state = await mockApi(page)
  await typeThenExpire(page, state)

  await recovery(page).getByRole("button", { name: "Sign out" }).click()

  await expect(page.getByRole("button", { name: "Sign in", exact: true })).toBeVisible()
  await expect(page.getByRole("dialog")).toHaveCount(0)
})
