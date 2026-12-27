import AxeBuilder from "@axe-core/playwright"
import { test, expect, type Page } from "@playwright/test"
import { mockBranding } from "./branding-mock"

/**
 * Signing in to other applications with an account here (spec 052, ADR-079), against a
 * mocked API: an administrator registers one and sees its secret once; a person approves
 * a sign-in, is refused when not a member, and proves who they are again when asked.
 */
const org = "a0000000-0000-4000-8000-000000000001"
const api = "http://127.0.0.1:8001"
const back = "https://shifts.example.com/oauth/callback"
const at = (seconds: number) => new Date(Date.now() + seconds * 1000).toISOString()

type Options = { manage?: boolean; signedIn?: boolean; refusal?: "not_member" | "application_off"; organization?: string | null }

async function setup(page: Page, { manage = true, signedIn = true, refusal, organization = "Example Tower" }: Options = {}) {
  const errors: string[] = []
  page.on("pageerror", (error) => errors.push(error.message))
  const calls: Array<{ method: string; path: string; body: unknown }> = []
  const state = { signedIn, applications: [] as Array<Record<string, unknown>>, approvals: [] as Array<Record<string, unknown>>, conflict: false }
  await page.route("https://shifts.example.com/**", (route) => route.fulfill({ status: 200, contentType: "text/html", body: "<title>Shift log</title><p>Back at the app</p>" }))
  await page.route("**/oauth/authorize**", (route) => {
    calls.push({ method: "GET", path: "/oauth/authorize", body: new URL(route.request().url()).search })
    // A mocked redirect's target would not be intercepted, so the page goes there itself.
    return route.fulfill({ status: 200, contentType: "text/html", body: `<script>location.replace(${JSON.stringify(`${back}?code=abc&state=s`)})</script>` })
  })
  await page.route("**/oauth/logout**", async (route) => {
    calls.push({ method: "GET", path: "/oauth/logout", body: new URL(route.request().url()).search })
    // A slow answer leaves the page up long enough to go there twice.
    await new Promise((resolve) => setTimeout(resolve, 400))
    return route.fulfill({ status: 200, contentType: "text/html", body: `<script>location.replace("https://shifts.example.com/signed-out")</script>` })
  })
  await page.route("**/sanctum/csrf-cookie", (route) => route.fulfill({ status: 204 }))
  await page.route("**/api/**", async (route) => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    const json = (data: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) })
    if (request.method() !== "GET") calls.push({ method: request.method(), path, body: request.postDataJSON() })
    const me = {
      id: 7,
      name: "Ada Operator",
      email: "ada@example.test",
      email_verified_at: at(-86_400),
      capabilities: { platform_administration: false },
      organizations: [
        { uuid: org, name: "Example Tower", slug: "example-tower", capabilities: { manage_administration: manage, features: { device_adapters: true }, devices: { view: true, manage: true, command: true }, sign_in_apps: { manage } } },
      ],
    }
    if (path === "/api/v1/auth/login") {
      state.signedIn = true
      return json({ data: me })
    }
    if (path === "/api/v1/auth/logout") {
      state.signedIn = false
      return route.fulfill({ status: 204 })
    }
    if (path === "/api/v1/me") return state.signedIn ? json({ data: me }) : json({ message: "Unauthenticated." }, 401)
    if (path === "/api/v1/auth/confirm-password") return (request.postDataJSON() as { password: string }).password === "right" ? route.fulfill({ status: 204 }) : json({ message: "Wrong.", errors: { password: ["That password is not right."] } }, 422)
    const one = path.match(/\/sign-in-applications\/([^/]+)(\/secret|\/sign-ins)?$/)
    if (one) {
      const app = state.applications.find((each) => each.uuid === one[1])
      if (!app) return json({ message: "This sign-in app is not here any more." }, 404)
      if (one[2] === "/sign-ins") {
        const now = new URL(request.url()).searchParams.get("page") === "2" ? 2 : 1
        const row = (id: number) => ({ user: { id, name: `Person ${id}`, email: `person.${id}@example.test` }, signed_in_at: at(-id * 60), ended_at: id % 2 ? null : at(-id), ended_reason: id % 2 ? null : "signed_out" })
        return json({ data: now === 1 ? Array.from({ length: 25 }, (_, i) => row(i + 1)) : [row(26)], meta: { current_page: now, last_page: 2, total: 26 } })
      }
      if (one[2] === "/secret") return json({ data: { ...app, client_secret: "another-secret-shown-once" } })
      if (request.method() === "DELETE") {
        state.applications = state.applications.filter((each) => each !== app)
        return route.fulfill({ status: 204 })
      }
      if (state.conflict) return json({ message: "This sign-in app was changed by someone else. Reload it and try again." }, 409)
      Object.assign(app, request.postDataJSON(), { revision: Number(app.revision) + 1 })
      return json({ data: app })
    }
    if (path === "/api/v1/me/sign-in-approvals") return json({ data: state.approvals })
    if (path.startsWith("/api/v1/me/sign-in-approvals/")) {
      state.approvals = state.approvals.filter((each) => !path.endsWith(String(each.uuid)))
      return route.fulfill({ status: 204 })
    }
    if (path === "/api/v1/me/security") return json({ data: { two_step: { enabled: false, required: false, required_by: null, confirmed_at: null, recovery_codes_remaining: 0 }, passkeys: { available: true, items: [] } } })
    if (path === `/api/v1/organizations/${org}/sign-in-applications`) {
      if (request.method() === "GET") return json({ data: state.applications })
      const values = request.postDataJSON() as { name: string; confidential: boolean; redirect_uris: string[] }
      if (values.name === "Taken away") return json({ message: "An address is not allowed.", errors: { "redirect_uris.0": ["The address is not allowed."] } }, 422)
      const made = { uuid: `b0000000-0000-4000-8000-00000000000${state.applications.length}`, issuer: "https://api.example.com", client_id: "c0000000-0000-4000-8000-000000000001", enabled: true, revision: 1, created_at: at(-5), ...values }
      state.applications.push(made)
      return json({ data: { ...made, ...(values.confidential && { client_secret: "example-secret-shown-once" }) } }, 201)
    }
    if (path === "/api/v1/sign-in-authorizations/current")
      return json({
        data: {
          auth_token: "pending-token",
          application: { name: "Shift log", organization },
          redirect_host: "shifts.example.com",
          scopes: ["openid", "profile", "email"],
          refusal: refusal ?? null,
          again_url: `${api}/oauth/authorize?client_id=c1&scope=openid`,
        },
      })
    if (path === "/api/v1/sign-in-authorizations/approve") return json({ data: { redirect_to: `${back}?code=abc&state=s` } })
    if (path === "/api/v1/sign-in-authorizations/deny") return json({ data: { redirect_to: `${back}?error=access_denied&state=s` } })
    return json({ data: [], meta: { current_page: 1, last_page: 1, total: 0 } })
  })
  await mockBranding(page)
  return { errors, calls, state }
}

const accessible = async (page: Page) => {
  await page.evaluate(() => Promise.all(document.getAnimations().map((animation) => animation.finished.catch(() => undefined))))
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])
}

test("an administrator adds an app and sees its secret once", async ({ page }) => {
  const { errors, calls } = await setup(page)
  await page.goto(`/organizations/${org}/settings/sign-in-apps`)
  await expect(page.getByRole("heading", { name: "Sign-in apps", exact: true })).toBeVisible()
  await expect(page.getByText("No sign-in apps yet")).toBeVisible()
  await accessible(page)

  await page.getByRole("button", { name: "Add app" }).click()
  const form = page.getByRole("dialog", { name: "Add a sign-in app" })
  await form.getByLabel("Name").fill("Shift log")
  await form.getByLabel("Return addresses").fill("http://shifts.example.com/")
  await form.getByRole("button", { name: "Add app" }).click()
  await expect(form.getByText("http://shifts.example.com/ must start with https://.")).toBeVisible()
  await form.getByLabel("Return addresses").fill(back)
  await accessible(page)
  await form.getByRole("button", { name: "Add app" }).click()

  const ready = page.getByRole("dialog", { name: "Shift log is ready" })
  await expect(ready.getByText("example-secret-shown-once")).toBeVisible()
  await expect(ready.getByText("https://api.example.com", { exact: true })).toBeVisible()
  await accessible(page)
  await page.keyboard.press("Escape")
  await expect(ready).toBeVisible()
  await ready.getByRole("button", { name: "Done" }).click()
  await expect(page.getByText("example-secret-shown-once")).toHaveCount(0)
  await expect(page.getByRole("table", { name: "Sign-in apps" }).getByRole("row").filter({ hasText: "Shift log" })).toContainText(back)
  expect(calls).toContainEqual({ method: "POST", path: `/api/v1/organizations/${org}/sign-in-applications`, body: { name: "Shift log", confidential: true, redirect_uris: [back] } })
  expect(errors).toEqual([])
})

test("an app in a browser gets no secret, and a refusal stays by its field", async ({ page }) => {
  await setup(page)
  await page.goto(`/organizations/${org}/settings/sign-in-apps`)
  await page.getByRole("button", { name: "Add app" }).click()
  const form = page.getByRole("dialog", { name: "Add a sign-in app" })
  await form.getByLabel("Name").fill("Taken away")
  await form.getByRole("radio", { name: /In a browser or on a device/ }).click()
  await form.getByLabel("Return addresses").fill("http://localhost:3000/callback")
  await form.getByRole("button", { name: "Add app" }).click()
  await expect(form.getByText("The address is not allowed.")).toBeVisible()
  await form.getByLabel("Name").fill("Phone app")
  await form.getByRole("button", { name: "Add app" }).click()
  await expect(page.getByRole("dialog", { name: "Phone app is ready" }).getByText("It has no secret. The app must use PKCE with S256.")).toBeVisible()
})

test("the page is hidden without the permission", async ({ page }) => {
  await setup(page, { manage: false })
  await page.goto(`/organizations/${org}/settings/general`)
  await expect(page.getByRole("heading", { name: "General", exact: true })).toBeVisible()
  await expect(page.getByRole("link", { name: "Sign-in apps" })).toHaveCount(0)
  await page.goto(`/organizations/${org}/settings/sign-in-apps`)
  await expect(page.getByText("Sign-in apps unavailable")).toBeVisible()
})

test("a person approves a sign-in and goes back to the app", async ({ page }) => {
  const { errors, calls } = await setup(page)
  await page.goto("/authorize")
  await expect(page.getByRole("heading", { name: "Sign in to Shift log", level: 1 })).toBeVisible()
  await expect(page.getByText("Added by Example Tower")).toBeVisible()
  await expect(page.getByText("shifts.example.com")).toBeVisible()
  await expect(page.getByRole("listitem").filter({ hasText: "Your email address" })).toContainText("ada@example.test")
  await accessible(page)
  await page.getByRole("button", { name: "Sign in", exact: true }).click()
  await expect(page).toHaveURL(/shifts\.example\.com\/oauth\/callback\?code=/)
  expect(calls).toContainEqual({ method: "POST", path: "/api/v1/sign-in-authorizations/approve", body: { auth_token: "pending-token" } })
  expect(errors).toEqual([])
})

test("someone who is not a member is told so and can go back", async ({ page }) => {
  await setup(page, { refusal: "not_member" })
  await page.goto("/authorize")
  await expect(page.getByRole("heading", { name: "You cannot sign in to Shift log" })).toBeVisible()
  await expect(page.getByText("Only members of Example Tower can sign in to it")).toBeVisible()
  await expect(page.getByRole("button", { name: "Sign in", exact: true })).toHaveCount(0)
  await accessible(page)
  await page.getByRole("button", { name: "Back to Shift log" }).click()
  await expect(page).toHaveURL(/error=access_denied/)
})

test("another account signs out here and starts the request again", async ({ page }) => {
  const { calls } = await setup(page)
  await page.goto("/authorize")
  await page.getByRole("button", { name: "Use another account" }).click()
  await expect(page).toHaveURL(/shifts\.example\.com/)
  expect(calls.map((call) => call.path)).toEqual(expect.arrayContaining(["/api/v1/auth/logout", "/oauth/authorize"]))
})

test("somebody signed out signs in here, then goes on to the app", async ({ page }) => {
  const { calls } = await setup(page, { signedIn: false })
  await page.goto(`/authorize?${new URLSearchParams({ return: `${api}/oauth/authorize?client_id=c1&scope=openid` })}`)
  await expect(page.getByText("Sign in here to continue to the app that sent you.")).toBeVisible()
  await page.getByLabel("Email address").fill("ada@example.test")
  await page.getByLabel("Password").fill("right")
  await page.getByRole("button", { name: "Sign in", exact: true }).click()
  await expect(page).toHaveURL(/shifts\.example\.com/)
  expect(calls).toContainEqual({ method: "GET", path: "/oauth/authorize", body: "?client_id=c1&scope=openid" })
})

test("an app that asks again gets the password again, not a sign-out", async ({ page }) => {
  const { calls } = await setup(page)
  await page.goto(`/authorize?${new URLSearchParams({ again: "1", return: `${api}/oauth/authorize?client_id=c1&prompt=login` })}`)
  await expect(page.getByRole("heading", { name: "Confirm it's you" })).toBeVisible()
  await accessible(page)
  await page.getByLabel("Password").fill("wrong")
  await page.getByRole("button", { name: "Confirm" }).click()
  await expect(page.getByText("That password is not right.")).toBeVisible()
  await page.getByLabel("Password").fill("right")
  await page.getByRole("button", { name: "Confirm" }).click()
  await expect(page).toHaveURL(/shifts\.example\.com/)
  expect(calls.map((call) => call.path)).not.toContain("/api/v1/auth/logout")
})

test("a link elsewhere is never followed, and a broken request is explained to anyone", async ({ page }) => {
  await setup(page)
  for (const query of ["", "again=1&"]) {
    await page.goto(`/authorize?${query}${new URLSearchParams({ return: "https://evil.example.net/oauth/authorize" })}`)
    await expect(page.getByText("This link does not lead to an app's sign-in.")).toBeVisible()
  }
  await setup(page, { signedIn: false })
  await page.goto("/authorize?problem=return_address")
  await expect(page.getByRole("heading", { name: "This app is not set up correctly" })).toBeVisible()
  await expect(page.getByLabel("Password")).toHaveCount(0)
  await accessible(page)
})

const existing = (values: Record<string, unknown> = {}) => ({
  uuid: "b0000000-0000-4000-8000-000000000009",
  name: "Shift log",
  issuer: "https://api.example.com",
  client_id: "c0000000-0000-4000-8000-000000000009",
  confidential: true,
  redirect_uris: [back],
  enabled: true,
  revision: 4,
  created_at: at(-86_400),
  ...values,
})

const choose = async (page: Page, item: string) => {
  await page.getByRole("button", { name: "Actions for Shift log" }).click()
  await page.getByRole("menuitem", { name: item }).click()
}

test("an app is changed, turned off and on, and removed", async ({ page }) => {
  const { calls, state, errors } = await setup(page)
  state.applications.push(existing())
  await page.goto(`/organizations/${org}/settings/sign-in-apps`)

  await choose(page, "Edit")
  const editor = page.getByRole("dialog", { name: "Edit Shift log" })
  await expect(editor.getByText("Where it runs")).toHaveCount(0)
  await editor.getByLabel("Name").fill("Shift book")
  await editor.getByLabel("Return addresses").fill(`${back}\nhttps://shifts.example.com/second`)
  await editor.getByRole("button", { name: "Save" }).click()
  await expect(page.getByRole("cell", { name: "Shift book", exact: true })).toBeVisible()
  expect(calls.at(-1)).toMatchObject({ method: "PATCH", body: { revision: 4, name: "Shift book", redirect_uris: [back, "https://shifts.example.com/second"] } })

  state.applications[0].name = "Shift log"
  await page.reload()
  await choose(page, "Turn off")
  await page.getByRole("alertdialog", { name: "Turn off Shift log?" }).getByRole("button", { name: "Turn off" }).click()
  await expect(page.getByRole("cell", { name: "Off", exact: true })).toBeVisible()
  expect(calls.at(-1)).toMatchObject({ method: "PATCH", body: { revision: 5, enabled: false } })
  await choose(page, "Turn on")
  await expect(page.getByRole("cell", { name: "On", exact: true })).toBeVisible()

  await choose(page, "Remove")
  await page.getByRole("alertdialog", { name: "Remove Shift log?" }).getByRole("button", { name: "Remove" }).click()
  await expect(page.getByText("No sign-in apps yet")).toBeVisible()
  expect(errors).toEqual([])
})

test("an app the platform turned off is not turned on here", async ({ page }) => {
  const { state } = await setup(page)
  state.applications.push(existing({ enabled: false, stopped_by_platform: true }))
  await page.goto(`/organizations/${org}/settings/sign-in-apps`)
  await expect(page.getByRole("cell", { name: "Off, by the platform", exact: true })).toBeVisible()
  await page.getByRole("button", { name: "Actions for Shift log" }).click()
  await expect(page.getByRole("menuitem")).toHaveText(["Edit", "Who signed in", "Replace secret", "Remove"])
})

test("a change somebody else got to first is refused in the editor", async ({ page }) => {
  const { state } = await setup(page)
  state.applications.push(existing())
  state.conflict = true
  await page.goto(`/organizations/${org}/settings/sign-in-apps`)
  await choose(page, "Edit")
  const editor = page.getByRole("dialog", { name: "Edit Shift log" })
  await editor.getByLabel("Name").fill("Shift book")
  await editor.getByRole("button", { name: "Save" }).click()
  await expect(editor.getByText("changed by someone else")).toBeVisible()
  await expect(editor.getByLabel("Name")).toHaveValue("Shift book")
})

test("a new secret is shown once, and only for an app that keeps one", async ({ page }) => {
  const { state } = await setup(page)
  state.applications.push(existing())
  await page.goto(`/organizations/${org}/settings/sign-in-apps`)
  await choose(page, "Replace secret")
  await page.getByRole("alertdialog", { name: "Replace the secret of Shift log?" }).getByRole("button", { name: "Replace secret" }).click()
  const shown = page.getByRole("dialog", { name: "New secret for Shift log" })
  await expect(shown.getByText("another-secret-shown-once")).toBeVisible()
  await page.keyboard.press("Escape")
  await expect(shown).toBeVisible()
  await shown.getByRole("button", { name: "Done" }).click()
  await expect(page.getByText("another-secret-shown-once")).toHaveCount(0)

  state.applications[0].confidential = false
  await page.reload()
  await page.getByRole("button", { name: "Actions for Shift log" }).click()
  await expect(page.getByRole("menuitem", { name: "Edit" })).toBeVisible()
  await expect(page.getByRole("menuitem", { name: "Replace secret" })).toHaveCount(0)
})

test("a manager sees who signed in, page by page", async ({ page }) => {
  const { state } = await setup(page)
  state.applications.push(existing())
  await page.goto(`/organizations/${org}/settings/sign-in-apps`)
  await choose(page, "Who signed in")
  const sheet = page.getByRole("dialog", { name: "Who signed in to Shift log" })
  await expect(sheet.getByText("person.1@example.test")).toBeVisible()
  await expect(sheet.getByText("Signed out").first()).toBeVisible()
  await page.evaluate(() => Promise.all(document.getAnimations().map((animation) => animation.finished.catch(() => {}))))
  expect((await new AxeBuilder({ page }).include("[role=dialog]").analyze()).violations).toEqual([])
  await sheet.getByRole("button", { name: "Next", exact: true }).click()
  await expect(sheet.getByText("person.26@example.test")).toBeVisible()
})

test("a person sees the apps they sign in to and disconnects one", async ({ page }) => {
  const { state, calls } = await setup(page, { manage: false })
  await page.goto("/account/security")
  await expect(page.getByRole("heading", { name: "Passkeys" })).toBeVisible()
  await expect(page.getByText("Apps you sign in to")).toHaveCount(0)

  state.approvals.push({ uuid: "d0000000-0000-4000-8000-000000000001", application: { name: "Shift log", organization: "Example Tower", enabled: true }, scopes: ["openid", "profile", "email"], approved_at: at(-86_400), last_used_at: at(-3_600) })
  await page.reload()
  const panel = page.locator("[aria-labelledby=security-sign-in-apps]")
  await expect(panel.getByText("name and email address")).toBeVisible()
  await expect(panel.getByText("Added by Example Tower")).toBeVisible()
  await panel.getByRole("button", { name: "Disconnect Shift log" }).click()
  await page.getByRole("alertdialog", { name: "Disconnect Shift log?" }).getByRole("button", { name: "Disconnect" }).click()
  await expect(page.getByText("Apps you sign in to")).toHaveCount(0)
  expect(calls.at(-1)).toMatchObject({ method: "DELETE", path: "/api/v1/me/sign-in-approvals/d0000000-0000-4000-8000-000000000001" })
})

const signOutAt = `/sign-out?${new URLSearchParams({ return: `${api}/oauth/logout?client_id=c1&state=s` })}`

test("an app that asks to sign the person out here asks them first", async ({ page }) => {
  const { errors, calls } = await setup(page)
  await page.goto(signOutAt)
  await expect(page.getByRole("heading", { name: "Sign out here too?" })).toBeVisible()
  await expect(page.getByText("ada@example.test")).toBeVisible()
  await accessible(page)
  expect(calls).toEqual([])
  await page.getByRole("button", { name: "Sign out" }).click()
  await expect(page).toHaveURL("https://shifts.example.com/signed-out")
  expect(calls.map((call) => call.path)).toEqual(["/api/v1/auth/logout", "/oauth/logout"])
  expect(calls[1].body).toBe("?client_id=c1&state=s")
  expect(errors).toEqual([])
})

test("staying signed in changes nothing", async ({ page }) => {
  const { calls } = await setup(page)
  await page.goto(signOutAt)
  await page.getByRole("button", { name: "Stay signed in" }).click()
  await expect(page).not.toHaveURL(/sign-out/)
  await expect(page.getByRole("button", { name: /Ada Operator|Account/ }).first()).toBeVisible()
  expect(calls.filter((call) => /logout/.test(call.path))).toEqual([])
})

test("someone signed out already goes straight on, and only to this platform", async ({ page }) => {
  const { calls } = await setup(page, { signedIn: false })
  await page.goto(signOutAt)
  await expect(page).toHaveURL("https://shifts.example.com/signed-out")
  expect(calls.map((call) => call.path)).toEqual(["/oauth/logout"])
  await page.goto(`/sign-out?${new URLSearchParams({ return: "https://evil.example.net/oauth/logout" })}`)
  await expect(page.getByLabel("Email")).toBeVisible()
  expect(new URL(page.url()).host).not.toBe("evil.example.net")
})

test("a sign-out link that leads elsewhere ends at the sign-in page", async ({ page }) => {
  await setup(page)
  await page.goto(`/sign-out?${new URLSearchParams({ return: "https://evil.example.net/oauth/logout" })}`)
  await page.getByRole("button", { name: "Sign out" }).click()
  await expect(page.getByLabel("Email")).toBeVisible()
  expect(new URL(page.url()).host).not.toBe("evil.example.net")
})

test("an administrator says where people go after signing out, and what is told", async ({ page }) => {
  const { errors, calls, state } = await setup(page)
  state.applications.push(existing({ post_logout_redirect_uris: [], backchannel_logout_uri: null, sign_out_notice_failure: { http_status: 500, signed_out_at: at(-60), retrying: true } }))
  await page.goto(`/organizations/${org}/settings/sign-in-apps`)
  await expect(page.getByText("Sign-out notice failed")).toBeVisible()
  await choose(page, "Edit")
  const sheet = page.getByRole("dialog", { name: "Edit Shift log" })
  const notice = sheet.getByLabel("Sign-out notice address")
  await expect(notice).toBeHidden()
  await sheet.getByRole("button", { name: "Signing out (optional)" }).click()
  await expect(sheet.getByText("the app answered 500. It will be tried again.")).toBeVisible()
  await sheet.getByLabel("Sign-out return addresses").fill("https://shifts.example.com/signed-out")
  await notice.fill("https://elsewhere.example.net/notice")
  await sheet.getByRole("button", { name: "Save" }).click()
  await expect(sheet.getByText("It must be on the same host as a return address.")).toBeVisible()
  await accessible(page)
  await notice.fill("https://shifts.example.com/notice")
  await sheet.getByRole("button", { name: "Save" }).click()
  await expect(sheet).toBeHidden()
  expect(calls.at(-1)).toMatchObject({
    method: "PATCH",
    body: { revision: 4, post_logout_redirect_uris: ["https://shifts.example.com/signed-out"], backchannel_logout_uri: "https://shifts.example.com/notice" },
  })
  expect(errors).toEqual([])
})
