import { expect, test, type Page } from "@playwright/test"

// The admin app's lists: searching, clearing a search, and keeping the page while rows change.

const admin = {
  id: 1,
  name: "Platform Super Admin",
  email: "super-admin@example.test",
  email_verified_at: "2026-08-24T00:00:00.000000Z",
  is_super_admin: true,
  capabilities: { platform_administration: true, manage_organizations: true, manage_assistant: false, manage_tickets: true },
  organizations: [],
}

const organization = { uuid: "11111111-1111-4111-8111-111111111111", name: "Harbour Depot", slug: "harbour-depot" }

const stream = (id: number) => ({
  id,
  application: { uuid: `00000000-0000-4000-8000-${String(id).padStart(12, "0")}`, name: `Application ${String(id).padStart(2, "0")}` },
  opened_at: new Date(Date.UTC(2026, 10, 1, 0, id)).toISOString(),
  last_seen_at: "2026-11-01T01:00:00Z",
  device_count: 1,
  last_position: null,
})

async function mockApi(page: Page) {
  const state = { streams: 30 }
  const requests: URL[] = []
  await page.route("**/sanctum/csrf-cookie", (route) => route.fulfill({ status: 204 }))
  await page.route("**/api/v1/**", async (route) => {
    const url = new URL(route.request().url())
    requests.push(url)
    const json = (body: unknown) => route.fulfill({ json: body })
    const list = (data: unknown[]) => json({ data, meta: { current_page: 1, last_page: 1, per_page: 25, total: data.length, awaiting: 0 } })
    if (url.pathname === "/api/v1/me") return json({ data: admin })
    if (url.pathname === "/api/v1/admin/tickets/summary") return json({ data: { awaiting_team: 0 } })
    if (url.pathname.endsWith("/integration-streams")) return json({ data: Array.from({ length: state.streams }, (_, index) => stream(index + 1)) })
    if (url.pathname === "/api/v1/admin/organizations") {
      return list(organization.name.toLowerCase().includes((url.searchParams.get("search") ?? "").toLowerCase()) ? [organization] : [])
    }
    return list([])
  })
  return { state, requests }
}

test("clearing the ticket filters empties the search box", async ({ page }) => {
  await mockApi(page)
  await page.goto("/tickets?search=pump")
  const search = page.getByRole("searchbox", { name: "Search tickets" })
  await expect(search).toHaveValue("pump")

  await page.getByRole("button", { name: "Clear filters" }).click()

  await expect(page).not.toHaveURL(/search=/)
  await expect(search).toHaveValue("")
})

test("a space typed at the end of a ticket search is kept", async ({ page }) => {
  await mockApi(page)
  await page.goto("/tickets")
  const search = page.getByRole("searchbox", { name: "Search tickets" })

  await search.pressSequentially("pump ")

  await expect(page).toHaveURL(/search=pump/)
  await expect(search).toHaveValue("pump ")
})

test("a directory search asks once typing pauses, keeping the rows meanwhile", async ({ page }) => {
  const { requests } = await mockApi(page)
  await page.goto("/organizations")
  await expect(page.getByRole("row", { name: /Harbour Depot/ })).toBeVisible()
  const searches = () => requests.map((url) => url.searchParams.get("search")).filter(Boolean)

  await page.getByRole("searchbox", { name: "Search" }).pressSequentially("harbour", { delay: 30 })
  await expect(page.getByRole("row", { name: /Harbour Depot/ })).toBeVisible()

  await expect.poll(searches).toEqual(["harbour"])
})

test("a table stays on its page when its rows change, and goes back when the page is gone", async ({ page }) => {
  await page.clock.install()
  const { state } = await mockApi(page)
  await page.goto(`/organizations/${organization.uuid}/streams`)
  await page.getByRole("button", { name: "Next", exact: true }).click()
  await expect(page.getByRole("row", { name: /Application 26/ })).toBeVisible()

  state.streams = 31
  await page.clock.runFor(31_000)
  await expect(page.getByText("31 streams")).toBeVisible()
  await expect(page.getByText("Page 2 of 2")).toBeVisible()
  await expect(page.getByRole("row", { name: /Application 31/ })).toBeVisible()

  state.streams = 3
  await page.clock.runFor(31_000)
  await expect(page.getByRole("row", { name: /Application 01/ })).toBeVisible()
})
