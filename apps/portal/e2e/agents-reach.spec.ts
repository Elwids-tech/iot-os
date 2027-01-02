import AxeBuilder from "@axe-core/playwright"
import { test, expect, type Page } from "@playwright/test"
import { mockBranding } from "./branding-mock"

/**
 * An AI agent connected to every organization a person can open (spec 044), and the
 * review page where a person applies what an agent prepared (spec 004 User Story 5),
 * against a mocked API.
 */
const org = "a0000000-0000-4000-8000-000000000001"
const other = "a0000000-0000-4000-8000-000000000002"
const group = "e0000000-0000-4000-8000-000000000001"
const proposal = "e0000000-0000-4000-8000-0000000000a1"
const now = Date.now()
const at = (seconds: number) => new Date(now + seconds * 1000).toISOString()

async function setup(page: Page, { superAdmin = false, manage = true } = {}) {
  const errors: string[] = []
  page.on("pageerror", (error) => errors.push(error.message))
  const calls: Array<{ method: string; path: string; body: unknown }> = []
  const organization = {
    uuid: org,
    name: "Example Tower",
    slug: "example-tower",
    capabilities: {
      manage_administration: true,
      features: { device_adapters: true, agent_access: true, partner_connections: false },
      agents: { enabled: true, manage: true },
      devices: { view: true, manage: true, command: true },
      dashboards: { view: true, create: true, update: true },
    },
  }
  let status = "open"
  await page.route("https://claude.example.com/**", (route) => route.fulfill({ status: 200, contentType: "text/html", body: "<title>Agent</title><p>Connected</p>" }))
  await page.route("**/api/**", async (route) => {
    const request = route.request()
    const path = new URL(request.url()).pathname
    const json = (data: unknown, code = 200) => route.fulfill({ status: code, contentType: "application/json", body: JSON.stringify(data) })
    if (request.method() !== "GET") calls.push({ method: request.method(), path, body: request.postDataJSON() })
    if (path === "/api/v1/me")
      return json({
        data: {
          id: 7,
          name: "Ada Operator",
          email: "ada@example.test",
          email_verified_at: at(-86_400),
          is_super_admin: superAdmin,
          capabilities: { platform_administration: superAdmin },
          organizations: [organization],
        },
      })
    if (path === `/api/v1/organizations/${org}/context`) return json({ data: organization })
    if (path === `/api/v1/organizations/${org}/agent-access`)
      return json({ data: { agents_available: true, enabled: false, can_manage: manage, connector_url: "https://api.example.test/mcp", partner_connections: { available: false, enabled: false } } })
    if (path === "/api/v1/agent-authorizations/current")
      return json({
        data: {
          auth_token: "pending-token",
          client: { name: "Claude", self_declared: true, client_uri: null },
          redirect_host: "claude.example.com",
          organizations: [
            { uuid: org, name: "Example Tower", available: true, reason: null, can_manage: true },
            { uuid: other, name: "Harbour Works", available: true, reason: null, can_manage: false },
          ],
          access_levels: ["read", "draft"],
          application: null,
        },
      })
    if (path === "/api/v1/agent-authorizations/approve-all" || path === "/api/v1/agent-authorizations/approve")
      return json({ data: { redirect_to: "https://claude.example.com/callback?code=abc&state=s" } })
    if (path === `/api/v1/organizations/${org}/agent-reviews/${group}`)
      return json({
        data: {
          uuid: group,
          title: "Temperature gauges",
          status: status === "open" ? "open" : "done",
          agent: { name: "Claude" },
          created_at: at(-120),
          untrusted: "Titles and summaries come from the agent.",
          proposals: [
            {
              uuid: proposal,
              kind: "dashboard",
              status,
              summary: "One temperature gauge for each of 20 coolers.",
              diagnostics: [],
              blocking: false,
              waiting_for: null,
              content_hash: "hash-1",
              created_at: at(-120),
              expires_at: at(86_400 * 7),
              applied_at: status === "applied" ? at(0) : null,
              result: status === "applied" ? { dashboard_uuid: "d0000000-0000-4000-8000-000000000001", portal_url: "https://app.example.test/x" } : null,
              dashboard: { uuid: null, base_revision: null, name: "Cooler temperatures", panels: 20, devices: [{ uuid: "c1", name: "Cooler 01" }], copy_of: null, omitted_panels: [] },
            },
          ],
        },
      })
    if (path.endsWith(`/proposals/${proposal}/preview`))
      return json({ data: { name: "Cooler temperatures", widgets: [], layouts: [], defaults: null, tags: [], folder: null } })
    if (path === `/api/v1/organizations/${org}/agent-reviews/${group}/apply`) {
      status = "applied"
      return json({ data: { applied: [{ uuid: proposal, result: { dashboard_uuid: "d0000000-0000-4000-8000-000000000001", portal_url: "x" } }], failed: null } })
    }
    return json({ data: [], meta: { current_page: 1, last_page: 1, total: 0 } })
  })
  await mockBranding(page)
  return { errors, calls }
}

test("an agent is connected to all of a person's organizations by default", async ({ page }) => {
  const { errors, calls } = await setup(page)
  await page.goto("/connect")
  await expect(page.getByRole("heading", { name: "Connect an AI agent", level: 1 })).toBeVisible()
  await expect(page.getByRole("radio", { name: /All my organizations/ })).toBeChecked()
  await expect(page.getByText("Harbour Works")).toBeVisible()
  await expect(page.getByText(/goes to your own AI provider\. This platform neither chose that provider nor controls/)).toBeVisible()
  await page.getByRole("radio", { name: /Read and drafts/ }).click()
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])

  await page.getByRole("button", { name: "Approve" }).click()
  await expect(page).toHaveURL(/claude\.example\.com\/callback/)
  await expect.poll(() => calls).toContainEqual({ method: "POST", path: "/api/v1/agent-authorizations/approve-all", body: { auth_token: "pending-token", access_level: "draft" } })
  expect(errors).toEqual([])
})

test("one organization can still be chosen", async ({ page }) => {
  await setup(page)
  await page.goto("/connect")
  await page.getByRole("radio", { name: /One organization/ }).click()
  await expect(page.getByRole("button", { name: "Approve" })).toBeDisabled()
})

test("a super administrator is told the agent reaches every organization", async ({ page }) => {
  const { errors } = await setup(page, { superAdmin: true })
  await page.goto("/connect")
  await expect(page.getByRole("radio", { name: /Every organization/ })).toBeChecked()
  await expect(page.getByText("Every customer's organization")).toBeVisible()
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])
  expect(errors).toEqual([])
})

test("whoever switches agent access on is told where the data goes", async ({ page }) => {
  await setup(page)
  await page.goto(`/organizations/${org}/settings/ai-apps`)
  await expect(page.getByRole("switch", { name: "Allow AI agents in this organization" })).toBeVisible()
  await expect(page.getByText(/goes to that member's own AI provider, which this platform neither chose nor controls/)).toBeVisible()
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])
})

test("a member sees the same sentence without the switch", async ({ page }) => {
  await setup(page, { manage: false })
  await page.goto(`/organizations/${org}/settings/ai-apps`)
  await expect(page.getByText(/An organization administrator can switch it on/)).toBeVisible()
  await expect(page.getByRole("switch", { name: "Allow AI agents in this organization" })).toHaveCount(0)
  await expect(page.getByText(/goes to that member's own AI provider/)).toBeVisible()
})

test("a person previews and applies what an agent prepared", async ({ page }) => {
  const { errors, calls } = await setup(page)
  await page.goto(`/organizations/${org}/agent-reviews/${group}`)
  await expect(page.getByRole("heading", { name: "Temperature gauges" })).toBeVisible()
  await expect(page.getByText("One temperature gauge for each of 20 coolers.")).toBeVisible()
  await page.getByRole("button", { name: "Preview" }).click()
  await expect(page.getByRole("dialog", { name: "Cooler temperatures" })).toBeVisible()
  await page.keyboard.press("Escape")
  await expect(page.getByRole("dialog")).toHaveCount(0)
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])

  await page.getByRole("button", { name: "Apply all" }).click()
  await expect(page.getByRole("link", { name: /Open dashboard/ })).toBeVisible()
  await expect.poll(() => calls).toContainEqual({
    method: "POST",
    path: `/api/v1/organizations/${org}/agent-reviews/${group}/apply`,
    body: { proposals: [{ uuid: proposal, content_hash: "hash-1" }] },
  })
  expect(errors).toEqual([])
})
