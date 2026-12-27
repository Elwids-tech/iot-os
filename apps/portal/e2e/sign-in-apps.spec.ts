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
  const state = { signedIn, applications: [] as Array<Record<string, unknown>> }
  await page.route("https://shifts.example.com/**", (route) => route.fulfill({ status: 200, contentType: "text/html", body: "<title>Shift log</title><p>Back at the app</p>" }))
  await page.route("**/oauth/authorize**", (route) => {
    calls.push({ method: "GET", path: "/oauth/authorize", body: new URL(route.request().url()).search })
    // A mocked redirect's target would not be intercepted, so the page goes there itself.
    return route.fulfill({ status: 200, contentType: "text/html", body: `<script>location.replace(${JSON.stringify(`${back}?code=abc&state=s`)})</script>` })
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
  return { errors, calls }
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
