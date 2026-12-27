import { expect, test, type Page, type Route } from "@playwright/test"

// Sign-in apps in the admin app (spec 052 US3), against a mocked API: the platform's own
// are managed here, and an organization's can only be turned off.

type App = {
  uuid: string
  name: string
  issuer: string
  client_id: string
  confidential: boolean
  redirect_uris: string[]
  enabled: boolean
  stopped_by_platform: boolean
  revision: number
  created_at: string
  organization: { uuid: string; name: string } | null
  trusted: boolean
}

const app = (over: Partial<App> & Pick<App, "uuid" | "name">): App => ({
  issuer: "https://api.example.com",
  client_id: `client-${over.uuid}`,
  confidential: true,
  redirect_uris: ["https://status.example.com/oauth/callback"],
  enabled: true,
  stopped_by_platform: false,
  revision: 1,
  created_at: "2026-12-20T08:00:00Z",
  organization: null,
  trusted: false,
  ...over,
})

const json = (route: Route, body: unknown, status = 200) => route.fulfill({ status, json: body })

async function open(page: Page, { superAdmin = true, offered = true, apps }: { superAdmin?: boolean; offered?: boolean; apps?: App[] } = {}) {
  const list = apps ?? [
    app({ uuid: "p1", name: "Status page" }),
    app({ uuid: "p2", name: "Help desk", trusted: true }),
    app({ uuid: "o1", name: "Shift log", organization: { uuid: "acme", name: "Acme Water" } }),
  ]
  const sent: { call: string; body: unknown }[] = []
  await page.route("**/sanctum/csrf-cookie", (route) => route.fulfill({ status: 204 }))
  await page.route("**/api/v1/**", async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname.replace("/api/v1", "")
    const method = request.method()
    const body = request.postDataJSON?.() ?? null
    if (path === "/me")
      return json(route, {
        data: {
          id: 1,
          name: "Platform Admin",
          email: "admin@example.test",
          email_verified_at: "2026-08-24T00:00:00Z",
          is_super_admin: superAdmin,
          capabilities: { platform_administration: true, manage_organizations: true, manage_assistant: false, manage_tickets: false, ...(offered ? { sign_in_apps: true } : {}) },
          organizations: [],
        },
      })
    const base = "/admin/sign-in-applications"
    if (path === base && method === "GET") {
      const search = (url.searchParams.get("search") ?? "").toLowerCase()
      const data = list.filter((each) => `${each.name} ${each.organization?.name ?? ""}`.toLowerCase().includes(search))
      return json(route, {
        data,
        links: { first: null, last: null, prev: null, next: null },
        meta: { current_page: 1, from: 1, last_page: 1, links: [], path: "", per_page: 25, to: data.length, total: data.length },
      })
    }
    if (!path.startsWith(base)) return json(route, { data: [], links: {}, meta: { current_page: 1, last_page: 1, per_page: 25, total: 0 } })
    sent.push({ call: `${method} ${path.slice(base.length)}`, body })
    if (path === base) {
      const made = app({ uuid: "p9", ...(body as Pick<App, "name" | "confidential" | "redirect_uris" | "trusted">) })
      list.push(made)
      return json(route, { data: { ...made, ...(made.confidential ? { client_secret: "shown-once" } : {}) } }, 201)
    }
    const [, uuid, secret] = path.slice(base.length).split("/")
    const found = list.find((each) => each.uuid === uuid)
    if (!found) return json(route, { message: "This sign-in app is not here any more." }, 404)
    if (method === "DELETE") {
      list.splice(list.indexOf(found), 1)
      return route.fulfill({ status: 204 })
    }
    if (secret) return json(route, { data: { ...found, client_secret: "another-secret" } })
    const change = body as { revision: number; enabled?: boolean; name?: string; redirect_uris?: string[] }
    if (change.revision !== found.revision) return json(route, { message: "This sign-in app was changed by someone else. Reload it and try again." }, 409)
    Object.assign(found, change, { revision: found.revision + 1 })
    if (found.organization && change.enabled !== undefined) found.stopped_by_platform = !change.enabled
    return json(route, { data: found })
  })
  await page.goto("/sign-in-apps")
  return { sent, list }
}

const row = (page: Page, name: string) => page.getByRole("row", { name: new RegExp(name) })
async function choose(page: Page, name: string, action: string) {
  await row(page, name).getByRole("button", { name: /Actions|More/ }).click()
  await page.getByRole("menuitem", { name: action }).click()
}

test("an app of the platform is added, and its secret is shown once", async ({ page }) => {
  const { sent } = await open(page)
  await expect(row(page, "Status page")).toContainText("Everyone with an account")
  await expect(row(page, "Help desk")).toContainText("Signed in without asking")
  await expect(row(page, "Shift log")).toContainText("Members of Acme Water")

  await page.getByRole("button", { name: "Add app" }).click()
  const dialog = page.getByRole("dialog", { name: "Add a sign-in app" })
  await dialog.getByRole("button", { name: "Add app" }).click()
  await expect(dialog.getByText("Enter a name.")).toBeVisible()
  await expect(dialog.getByText("Enter at least one address.")).toBeVisible()
  await dialog.getByLabel("Name").fill("Wiki")
  await dialog.getByLabel("Return addresses").fill("http://wiki.example.com/cb")
  await expect(dialog.getByText("must start with https://")).toBeVisible()
  await dialog.getByLabel("Return addresses").fill("https://wiki.example.com/cb")
  await dialog.getByRole("switch", { name: "Sign people in without asking" }).click()
  await dialog.getByRole("button", { name: "Add app" }).click()

  const ready = page.getByRole("dialog", { name: "Wiki is ready" })
  await expect(ready.getByText("shown-once")).toBeVisible()
  await expect(ready.getByText("https://api.example.com", { exact: true })).toBeVisible()
  await page.keyboard.press("Escape")
  await expect(ready).toBeVisible()
  await ready.getByRole("button", { name: "Done" }).click()
  await expect(row(page, "Wiki")).toBeVisible()
  await expect(page.getByText("shown-once")).toHaveCount(0)
  expect(sent).toEqual([{ call: "POST ", body: { name: "Wiki", confidential: true, redirect_uris: ["https://wiki.example.com/cb"], trusted: true } }])
})

test("it is changed, turned off and on, given another secret and removed", async ({ page }) => {
  const { sent, list } = await open(page)
  await choose(page, "Status page", "Edit")
  const editor = page.getByRole("dialog", { name: "Edit Status page" })
  await expect(editor.getByRole("switch")).toHaveCount(0)
  await editor.getByLabel("Name").fill("Status board")
  await editor.getByRole("button", { name: "Save" }).click()
  await expect(row(page, "Status board")).toBeVisible()

  await choose(page, "Status board", "Turn off")
  await page.getByRole("alertdialog").getByRole("button", { name: "Turn off" }).click()
  await expect(row(page, "Status board")).toContainText("Off")
  await choose(page, "Status board", "Turn on")
  await expect(row(page, "Status board")).toContainText("On")

  await choose(page, "Status board", "Replace secret")
  await page.getByRole("alertdialog").getByRole("button", { name: "Replace secret" }).click()
  const secret = page.getByRole("dialog", { name: "New secret for Status board" })
  await expect(secret.getByText("another-secret")).toBeVisible()
  await secret.getByRole("button", { name: "Done" }).click()

  // Somebody else changed it: they are told, and the next try has the new one.
  list[0].revision = 9
  await choose(page, "Status board", "Turn off")
  await page.getByRole("alertdialog").getByRole("button", { name: "Turn off" }).click()
  await expect(page.getByText("changed by someone else")).toBeVisible()
  await expect(page.getByRole("alertdialog")).toHaveCount(0)

  await choose(page, "Status board", "Remove")
  await page.getByRole("alertdialog").getByRole("button", { name: "Remove" }).click()
  await expect(row(page, "Status board")).toHaveCount(0)
  expect(sent.map((each) => each.call)).toEqual(["PATCH /p1", "PATCH /p1", "PATCH /p1", "POST /p1/secret", "PATCH /p1", "DELETE /p1"])
})

test("an organization's app can only be turned off, and then only here on again", async ({ page }) => {
  const { sent } = await open(page)
  await row(page, "Shift log").getByRole("button", { name: /Actions|More/ }).click()
  await expect(page.getByRole("menuitem")).toHaveText(["Turn off"])
  await page.getByRole("menuitem", { name: "Turn off" }).click()
  await expect(page.getByRole("alertdialog")).toContainText("Acme Water cannot turn it on again; you can.")
  await page.getByRole("alertdialog").getByRole("button", { name: "Turn off" }).click()
  await expect(row(page, "Shift log")).toContainText("Off, by the platform")
  await choose(page, "Shift log", "Turn on")
  await expect(row(page, "Shift log")).toContainText("On")
  expect(sent.map((each) => each.body)).toEqual([
    { revision: 1, enabled: false },
    { revision: 2, enabled: true },
  ])
})

test("a platform administrator who is not a super administrator leaves trusted apps alone", async ({ page }) => {
  await open(page, { superAdmin: false })
  await expect(row(page, "Help desk")).toBeVisible()
  await expect(row(page, "Help desk").getByRole("button", { name: /Actions|More/ })).toHaveCount(0)
  await page.getByRole("button", { name: "Add app" }).click()
  await expect(page.getByRole("dialog").getByRole("switch")).toHaveCount(0)
})

test("the page is not there while the platform does not offer it", async ({ page }) => {
  await open(page, { offered: false })
  await expect(page).toHaveURL(/\/organizations$/)
  await expect(page.getByRole("link", { name: "Organizations" })).toBeVisible()
  await expect(page.getByRole("link", { name: "Sign-in apps" })).toHaveCount(0)
})

test("it is told of sign-outs at an address of its own", async ({ page }) => {
  const { sent } = await open(page, { apps: [app({ uuid: "p1", name: "Status page", sign_out_notice_failure: { http_status: null, signed_out_at: "2026-12-27T08:00:00Z", retrying: false } })] })
  await expect(row(page, "Status page")).toContainText("Sign-out notice failed")
  await choose(page, "Status page", "Edit")
  const editor = page.getByRole("dialog", { name: "Edit Status page" })
  await editor.getByRole("button", { name: "Signing out (optional)" }).click()
  await expect(editor.getByText("The last sign-out notice was not delivered: the app did not answer.")).toBeVisible()
  await editor.getByLabel("Sign-out notice address").fill("https://elsewhere.example.net/notice")
  await editor.getByRole("button", { name: "Save" }).click()
  await expect(editor.getByText("It must be on the same host as a return address.")).toBeVisible()
  await editor.getByLabel("Sign-out notice address").fill("https://status.example.com/notice")
  await editor.getByLabel("Sign-out return addresses").fill("https://status.example.com/bye")
  await editor.getByRole("button", { name: "Save" }).click()
  await expect(editor).toBeHidden()
  expect(sent.at(-1)).toMatchObject({ body: { revision: 1, backchannel_logout_uri: "https://status.example.com/notice", post_logout_redirect_uris: ["https://status.example.com/bye"] } })
})
