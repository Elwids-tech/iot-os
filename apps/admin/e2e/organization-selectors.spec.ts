import { expect, test, type Page } from "@playwright/test"

// The API pages the organization directory (at most 100 a page), so every organization
// selector searches it on the server rather than listing one page.

const admin = {
  id: 1,
  name: "Platform Super Admin",
  email: "super-admin@example.test",
  email_verified_at: "2026-08-24T00:00:00.000000Z",
  is_super_admin: true,
  capabilities: { platform_administration: true, manage_organizations: true, manage_assistant: false, manage_tickets: true },
  organizations: [],
}

const organizations = Array.from({ length: 140 }, (_, index) => {
  const number = String(index + 1).padStart(3, "0")
  return { uuid: `00000000-0000-4000-8000-000000000${number}`, name: `Organization ${number}`, slug: `organization-${number}` }
})
const last = organizations[organizations.length - 1]

async function mockApi(page: Page) {
  const requests: URL[] = []
  await page.route("**/sanctum/csrf-cookie", (route) => route.fulfill({ status: 204 }))
  await page.route("**/api/v1/**", async (route) => {
    const url = new URL(route.request().url())
    requests.push(url)
    const json = (body: unknown) => route.fulfill({ json: body })
    const page_ = Number(url.searchParams.get("page") ?? 1)
    const perPage = Math.min(Number(url.searchParams.get("per_page") ?? 25), 100)
    const paginated = (items: unknown[]) =>
      json({
        data: items.slice((page_ - 1) * perPage, page_ * perPage),
        meta: { current_page: page_, last_page: Math.max(Math.ceil(items.length / perPage), 1), per_page: perPage, total: items.length, awaiting: 0 },
      })
    if (url.pathname === "/api/v1/me") return json({ data: admin })
    if (url.pathname === "/api/v1/admin/organizations") {
      const search = (url.searchParams.get("search") ?? "").toLowerCase()
      return paginated(organizations.filter((organization) => organization.name.toLowerCase().includes(search)))
    }
    const ceiling = url.pathname.match(/^\/api\/v1\/admin\/organizations\/([^/]+)\/permissions$/)
    if (ceiling)
      return json({ data: { organization: organizations.find((item) => item.uuid === ceiling[1]), restricted: false, permission_names: [], catalogue: [] } })
    if (url.pathname === "/api/v1/admin/tickets/summary") return json({ data: { awaiting_team: 0 } })
    return paginated([])
  })
  return requests
}

/** Opens the named selector within `scope`, searches it and picks the last organization. */
async function pickLast(page: Page, scope = page.locator("body")) {
  await scope.getByRole("combobox", { name: "Organization", exact: true }).click()
  await page.getByRole("combobox", { name: "Search organization" }).fill(last.name)
  await page.getByRole("option", { name: last.name }).click()
}

test("New role offers an organization beyond the first page", async ({ page }) => {
  await mockApi(page)
  await page.goto("/roles/new")

  await pickLast(page)
  await expect(page.getByRole("combobox", { name: "Organization", exact: true })).toHaveText(last.name)
})

test("Invite user offers an organization beyond the first page", async ({ page }) => {
  const requests = await mockApi(page)
  await page.goto("/users")
  await page.getByRole("button", { name: "Invite user" }).click()

  await pickLast(page, page.getByRole("dialog", { name: "Invite user" }))
  await expect.poll(() => requests.map((url) => url.pathname)).toContain(`/api/v1/admin/organizations/${last.uuid}/roles`)
})

for (const path of ["/users", "/roles"]) {
  test(`the ${path.slice(1)} filter reaches every organization and names the one in the address`, async ({ page }) => {
    await mockApi(page)
    await page.goto(path)
    await page.getByRole("button", { name: /^Filters?/ }).click()
    await pickLast(page)
    await expect(page).toHaveURL(new RegExp(`organization=${last.uuid}`))

    await page.reload()
    await expect(page.getByRole("group", { name: "Active filters" })).toContainText(last.name)
  })
}

test("the Tickets filter reaches every organization and names the one in the address", async ({ page }) => {
  await mockApi(page)
  await page.goto("/tickets")

  await pickLast(page)
  await expect(page).toHaveURL(new RegExp(`organization=${last.uuid}`))

  await page.reload()
  await expect(page.getByRole("combobox", { name: "Organization", exact: true })).toHaveText(last.name)
})

test("the invite dialog and a new role name the chosen organization before, and without, a lookup", async ({ page }) => {
  await mockApi(page)
  // The by-UUID lookup never answers usefully.
  await page.route("**/api/v1/admin/organizations/*/permissions", (route) => route.fulfill({ status: 500, json: {} }))

  await page.goto("/organizations?search=Organization+140")
  await page.getByRole("button", { name: `Actions for ${last.name}` }).click()
  await page.getByRole("menuitem", { name: "Invite user" }).click()
  const dialog = page.getByRole("dialog", { name: "Invite user" })
  await expect(dialog.getByRole("combobox", { name: "Organization", exact: true })).toHaveText(last.name)

  await page.goto(`/roles/new?organization=${last.uuid}`)
  await expect(page.getByRole("combobox", { name: "Organization", exact: true })).toHaveText("Selected organization")
  await expect(page.getByText("New role in the selected organization · 0 permissions")).toBeVisible()

  await page.getByRole("combobox", { name: "Organization", exact: true }).click()
  await page.getByRole("combobox", { name: "Search organization" }).fill("Organization 139")
  await page.getByRole("option", { name: "Organization 139" }).click()
  await expect(page.getByText("New role in Organization 139 · 0 permissions")).toBeVisible()
})
