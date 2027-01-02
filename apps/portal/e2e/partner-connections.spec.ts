import AxeBuilder from "@axe-core/playwright"
import { test, expect, type Page } from "@playwright/test"
import { mockBranding } from "./branding-mock"

/**
 * Applications acting for a person (spec 040 pull request 5, ADR-033), against a mocked
 * API: the connect page for a partner application offers only `operate` in its own
 * organization, and the AI apps settings switch it on and list its connections.
 */
const org = "a0000000-0000-4000-8000-000000000001"
const application = "f0000000-0000-4000-8000-000000000001"
const now = Date.now()
const at = (seconds: number) => new Date(now + seconds * 1000).toISOString()

async function setup(page: Page, learns?: string[]) {
  const errors: string[] = []
  page.on("pageerror", (error) => errors.push(error.message))
  const calls: Array<{ method: string; path: string; body: unknown }> = []
  const settings = {
    enabled: false,
    agents_available: false,
    can_manage: true,
    connector_url: "https://api.example.com/mcp",
    partner_connections: { available: true, enabled: false },
  }
  const organization = {
    uuid: org,
    name: "Example Tower",
    slug: "example-tower",
    capabilities: {
      manage_administration: true,
      features: { device_adapters: true, agent_access: false, partner_connections: true },
      agents: { enabled: false, manage: true },
      devices: { view: true, manage: true, command: true },
    },
  }
  const connection = {
    uuid: "c0000000-0000-4000-8000-000000000001",
    agent: { name: "Twin Studio", redirect_host: "twin.example.com" },
    organization: { uuid: org, name: "Example Tower" },
    access_level: "operate",
    application: { uuid: application, name: "Twin Studio" },
    created_at: at(-3600),
    last_used_at: at(-60),
    expires_at: at(86_400 * 90),
    state: "active",
    revoked_reason: null,
  }
  await page.route("https://twin.example.com/**", (route) => route.fulfill({ status: 200, contentType: "text/html", body: "<title>Twin</title><p>Connected</p>" }))
  await page.route("**/api/**", async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname
    const json = (data: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) })
    if (request.method() !== "GET") calls.push({ method: request.method(), path, body: request.postDataJSON() })
    if (path === "/api/v1/me")
      return json({ data: { id: 7, name: "Ada Operator", email: "ada@example.test", email_verified_at: at(-86_400), capabilities: { platform_administration: false }, organizations: [organization] } })
    if (path === `/api/v1/organizations/${org}/context`) return json({ data: organization })
    if (path === "/api/v1/agent-authorizations/current")
      return json({
        data: {
          auth_token: "pending-token",
          client: { name: "Twin Studio", self_declared: false, client_uri: null },
          redirect_host: "twin.example.com",
          organizations: [{ uuid: org, name: "Example Tower", available: true, reason: null, can_manage: true }],
          access_levels: ["operate"],
          application: { uuid: application, name: "Twin Studio" },
          ...(learns ? { identity_scopes: learns } : {}),
        },
      })
    if (path === "/api/v1/agent-authorizations/approve") return json({ data: { redirect_to: "https://twin.example.com/oauth/callback?code=abc&state=s" } })
    if (path === `/api/v1/organizations/${org}/agent-access`) {
      if (request.method() === "PUT") settings.partner_connections.enabled = (request.postDataJSON() as { partner_connections_enabled: boolean }).partner_connections_enabled
      return json({ data: settings })
    }
    if (path === "/api/v1/me/agent-connections" || path === `/api/v1/organizations/${org}/agent-connections`)
      return json({ data: [{ ...connection, user: { id: 7, name: "Ada Operator", email: "ada@example.test" } }] })
    return json({ data: [], meta: { current_page: 1, last_page: 1, total: 0 } })
  })
  await mockBranding(page)
  return { errors, calls }
}

test("one approval also names what a partner application learns of the person", async ({ page }) => {
  await setup(page, ["openid", "profile", "email"])
  await page.goto("/connect")
  await expect(page.getByText("It also learns who you are: your name, your email address and your account's ID here.")).toBeVisible()
  await expect(page.getByRole("button", { name: "Approve" })).toBeEnabled()
})

test("a partner application is connected only at operate, in its own organization", async ({ page }) => {
  const { errors, calls } = await setup(page)
  await page.goto("/connect")
  await expect(page.getByRole("heading", { name: "Let an application act for you", level: 1 })).toBeVisible()
  await expect(page.getByText("Application of Example Tower")).toBeVisible()
  await expect(page.getByText("It acts as you")).toBeVisible()
  await expect(page.getByText("Where the data goes")).toHaveCount(0)
  await expect(page.getByText("It also learns who you are")).toHaveCount(0)
  await expect(page.getByRole("radio")).toHaveCount(1)
  await expect(page.getByRole("radio", { name: /Operate/ })).toBeChecked()
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])

  await page.getByRole("button", { name: "Approve" }).click()
  await expect(page).toHaveURL(/twin\.example\.com\/oauth\/callback/)
  await expect.poll(() => calls).toContainEqual({
    method: "POST",
    path: "/api/v1/agent-authorizations/approve",
    body: { auth_token: "pending-token", organization_uuid: org, access_level: "operate" },
  })
  expect(errors).toEqual([])
})

test("an administrator switches applications acting for a person on, and sees who connected one", async ({ page }) => {
  const { errors, calls } = await setup(page)
  await page.goto(`/organizations/${org}/settings/ai-apps`)
  await expect(page.getByRole("heading", { name: "AI apps", exact: true })).toBeVisible()
  // This deployment offers no AI agents: only the partner switch.
  await expect(page.getByText("Agent access", { exact: true })).toHaveCount(0)
  await page.getByRole("switch", { name: "Allow applications to act for members" }).click()
  await expect(page.getByRole("switch", { name: "Allow applications to act for members" })).toBeChecked()
  await expect.poll(() => calls).toContainEqual({ method: "PUT", path: `/api/v1/organizations/${org}/agent-access`, body: { partner_connections_enabled: true } })

  const yours = page.getByRole("table", { name: "Your connected AI apps" })
  await expect(yours.getByRole("row").filter({ hasText: "Twin Studio" })).toContainText("Operate, for you")
  await yours.getByRole("button", { name: /^Actions for/ }).click()
  await expect(page.getByRole("menuitem", { name: "Activity" })).toHaveCount(0)
  await expect(page.getByRole("menuitem", { name: "Disconnect" })).toBeVisible()
  expect(errors).toEqual([])
})
