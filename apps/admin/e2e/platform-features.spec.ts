import AxeBuilder from "@axe-core/playwright"
import { expect, test, type Page, type Route } from "@playwright/test"

// Platform features (spec 049), against a mocked API: a super administrator turns them on or
// off, is told what turning one off stops, and changes the platform's name, links and map.

type Value = boolean | string | string[]

type Setting = {
  key: string
  value: Value
  source: "saved" | "server"
  server_value: Value
  saved_value: Value | null
  revision: number
  updated_at: string | null
  updated_by: { user_id: number; name: string } | null
  available: boolean
  unavailable_reason: string | null
  working: boolean
  effects: Record<string, number>
}

const setting = (key: string, over: Partial<Setting> = {}): Setting => ({
  key,
  value: false,
  source: "server",
  server_value: false,
  saved_value: null,
  revision: 0,
  updated_at: null,
  updated_by: null,
  available: true,
  unavailable_reason: null,
  working: true,
  effects: {},
  ...over,
})

/** What the AI assistant page reads: a provider without a key. */
const assistantSettings = (enabled: boolean) => ({
  enabled,
  help_enabled: false,
  configured: false,
  provider: "openai",
  model: "gpt-5.4-mini-2026-03-17",
  daily_budget_usd: 5,
  run_budget_usd: 0.25,
  sources: { provider: "environment", daily_budget_usd: "environment", run_budget_usd: "environment" },
  revision: 0,
  updated_at: null,
  today: { spent_usd: 0, reserved_usd: 0 },
  providers: [
    {
      id: "openai",
      label: "OpenAI",
      default_model: "gpt-5.4-mini-2026-03-17",
      models: [{ id: "gpt-5.4-mini-2026-03-17", label: "GPT-5.4 mini", input_usd_per_million: 0.75, output_usd_per_million: 4.5 }],
      key: { source: null, last_four: null, updated_at: null },
    },
  ],
})

const json = (route: Route, body: unknown, status = 200) => route.fulfill({ status, json: body })

async function open(page: Page, { superAdmin = true, settings }: { superAdmin?: boolean; settings?: Setting[] } = {}) {
  const list = settings ?? [
    setting("agents", { value: true, server_value: true, effects: { connections: 3 } }),
    setting("partner_connections", { effects: { connections: 0 } }),
    setting("sign_in_apps", { effects: { applications: 1 } }),
    // One of a later release, which this page does not know.
    setting("something_new"),
  ]
  const sent: string[] = []
  await page.route("**/sanctum/csrf-cookie", (route) => route.fulfill({ status: 204 }))
  await page.route("**/api/v1/**", async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname.replace("/api/v1", "")
    const method = request.method()
    if (path === "/me")
      return json(route, {
        data: {
          id: 1,
          name: "Platform Admin",
          email: "admin@example.test",
          email_verified_at: "2026-08-24T00:00:00Z",
          is_super_admin: superAdmin,
          capabilities: {
            platform_administration: true,
            manage_organizations: true,
            ...(superAdmin ? { manage_platform_settings: true, manage_assistant: true } : {}),
            ...(list.find((each) => each.key === "sign_in_apps")?.value ? { sign_in_apps: true } : {}),
          },
          organizations: [],
        },
      })
    const base = "/admin/platform-settings"
    const assistant = list.find((each) => each.key === "assistant")
    // Its answers about the portal can be on only while it is.
    const help = list.find((each) => each.key === "assistant_help")
    if (assistant && help) Object.assign(help, assistant.value ? { available: true, unavailable_reason: null, working: true } : { available: false, unavailable_reason: "assistant_off", working: !help.value })
    // Product analytics can be turned on only with a key and a privacy notice.
    const analytics = list.find((each) => each.key === "product_analytics")
    if (analytics) {
      const lacks = (key: string) => !list.find((each) => each.key === key)?.value
      const reason = lacks("product_analytics_key") ? "no_analytics_key" : lacks("privacy_notice_url") ? "no_privacy_notice" : null
      Object.assign(analytics, { available: !reason, unavailable_reason: reason, working: !reason || !analytics.value })
    }
    if (path === "/admin/assistant-settings" && assistant) return json(route, { data: assistantSettings(assistant.value) })
    if (path === base) return json(route, { data: list })
    if (!path.startsWith(base)) return json(route, { data: [], links: {}, meta: { current_page: 1, last_page: 1, per_page: 25, total: 0 } })
    const found = list.find((each) => each.key === path.slice(base.length + 1))!
    const body = (request.postDataJSON?.() ?? null) as { value: Value; revision: number } | null
    sent.push(`${method} ${found.key} ${body ? `${body.value} ${body.revision}` : url.search}`)
    const revision = body ? body.revision : Number(url.searchParams.get("revision"))
    if (revision !== found.revision) return json(route, { message: "Someone else changed this setting. Load the saved settings and try again." }, 409)
    if (typeof body?.value === "string" && body.value.startsWith("http:"))
      return json(route, { message: "The address must start with https://.", errors: { value: ["The address must start with https://."] } }, 422)
    const value = body ? body.value : found.server_value
    Object.assign(found, {
      value,
      source: body ? "saved" : "server",
      saved_value: body ? value : null,
      revision: found.revision + 1,
      updated_at: new Date().toISOString(),
      updated_by: { user_id: 1, name: "Platform Admin" },
    })
    return json(route, { data: found })
  })
  await page.goto("/settings/features")
  return { sent, list }
}

const row = (page: Page, name: string) => page.getByRole("listitem").filter({ has: page.getByRole("switch", { name, exact: true }) })
const toggle = (page: Page, name: string) => page.getByRole("switch", { name, exact: true })

/** Lets fades finish, so the check reads final colours. */
async function accessible(page: Page) {
  await page.waitForFunction(() => document.getAnimations().every((animation) => animation.playState !== "running"))
  const { violations } = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"]).analyze()
  expect(violations.map(({ id, nodes }) => `${id}: ${nodes.map((node) => node.html).join(" ")}`)).toEqual([])
}

test("a feature is turned on at once, and the menu follows", async ({ page }) => {
  const { sent } = await open(page)
  await expect(page.getByRole("switch")).toHaveCount(3)
  await expect(toggle(page, "AI agents")).toBeChecked()
  await expect(row(page, "Sign-in apps")).toContainText("Follows the server's value.")
  const menu = page.getByRole("link", { name: "Sign-in apps" })
  await expect(menu).toHaveCount(0)

  await toggle(page, "Sign-in apps").click()
  await expect(toggle(page, "Sign-in apps")).toBeChecked()
  await expect(row(page, "Sign-in apps")).toContainText("Set here, changed by Platform Admin")
  await expect(row(page, "Sign-in apps")).toContainText("The server's value is off.")
  await expect(menu).toBeVisible()
  await accessible(page)
  expect(sent).toEqual(["PUT sign_in_apps true 0"])
})

test("turning a feature off says what stops, and can be called off", async ({ page }) => {
  const { sent } = await open(page)
  await toggle(page, "AI agents").click()
  const dialog = page.getByRole("alertdialog", { name: "Turn off AI agents?" })
  await expect(dialog).toContainText("3 connections stop working")
  await accessible(page)
  await dialog.getByRole("button", { name: "Cancel" }).click()
  await expect(toggle(page, "AI agents")).toBeChecked()
  expect(sent).toEqual([])

  await toggle(page, "AI agents").click()
  await dialog.getByRole("button", { name: "Turn off" }).click()
  await expect(dialog).toHaveCount(0)
  await expect(toggle(page, "AI agents")).not.toBeChecked()

  // The server's value is on, so following it again asks nothing.
  await page.getByRole("button", { name: "Use the server's value for AI agents" }).click()
  await expect(toggle(page, "AI agents")).toBeChecked()
  await expect(row(page, "AI agents")).toContainText("Follows the server's value, changed by Platform Admin")
  expect(sent).toEqual(["PUT agents false 0", "DELETE agents ?revision=1"])
})

test("following a server that has it off is asked about too", async ({ page }) => {
  const { sent } = await open(page, {
    settings: [setting("sign_in_apps", { value: true, source: "saved", saved_value: true, revision: 4, updated_at: "2026-12-20T08:00:00Z", effects: { applications: 1 } })],
  })
  await expect(row(page, "Sign-in apps")).toContainText("Set here, changed")
  await page.getByRole("button", { name: "Use the server's value for Sign-in apps" }).click()
  const dialog = page.getByRole("alertdialog", { name: "Turn off Sign-in apps?" })
  await expect(dialog).toContainText("sign in to 1 application with their account")
  await expect(dialog).toContainText("stay so until the application asks again")
  await dialog.getByRole("button", { name: "Turn off" }).click()
  await expect(toggle(page, "Sign-in apps")).not.toBeChecked()
  expect(sent).toEqual(["DELETE sign_in_apps ?revision=4"])
})

test("another person's change is not overwritten", async ({ page }) => {
  const { list } = await open(page)
  await expect(toggle(page, "Partner connections")).not.toBeChecked()
  Object.assign(list[1], { revision: 2, value: true, source: "saved", saved_value: true })
  await toggle(page, "Partner connections").click()
  const alert = page.getByRole("alert").filter({ hasText: "The change was not saved" })
  await expect(alert).toContainText("Someone else changed this setting.")
  await expect(toggle(page, "Partner connections")).not.toBeChecked()
  await alert.getByRole("button", { name: "Load the saved settings" }).click()
  await expect(alert).toHaveCount(0)
  await expect(toggle(page, "Partner connections")).toBeChecked()
})

test("without signing keys nothing is turned on, and what is on can be turned off", async ({ page }) => {
  const lacking = { available: false, unavailable_reason: "no_signing_keys" }
  await open(page, { settings: [setting("agents", { ...lacking, value: true, server_value: true, working: false, effects: { connections: 0 } }), setting("sign_in_apps", lacking)] })
  await expect(row(page, "Sign-in apps")).toContainText("Cannot be turned on yet. The platform has no signing keys.")
  await expect(toggle(page, "Sign-in apps")).toBeDisabled()
  await accessible(page)
  await expect(row(page, "AI agents")).toContainText("On, but not working.")
  await toggle(page, "AI agents").click()
  await expect(page.getByRole("alertdialog")).toContainText("There are no connections now.")
  await page.getByRole("alertdialog").getByRole("button", { name: "Turn off" }).click()
  await expect(toggle(page, "AI agents")).not.toBeChecked()
  // The server has it on, and it cannot be turned on again.
  await expect(page.getByRole("button", { name: "Use the server's value for AI agents" })).toBeDisabled()
})

test("the assistant is turned on, then its answers about the portal", async ({ page }) => {
  const { sent } = await open(page, { settings: [setting("assistant"), setting("assistant_help")] })
  const answers = toggle(page, "Answers about the portal")
  await expect(row(page, "Answers about the portal")).toContainText("Cannot be turned on yet. The assistant is off.")
  await expect(answers).toBeDisabled()
  await toggle(page, "Assistant").click()
  await expect(toggle(page, "Assistant")).toBeChecked()
  await expect(answers).toBeEnabled()
  await expect(row(page, "Answers about the portal")).not.toContainText("The assistant is off")
  await answers.click()
  await expect(answers).toBeChecked()

  // Its answers are turned off without a question: nothing else stops.
  await answers.click()
  await expect(answers).not.toBeChecked()
  await answers.click()
  await expect(answers).toBeChecked()

  await toggle(page, "Assistant").click()
  const dialog = page.getByRole("alertdialog", { name: "Turn off Assistant?" })
  await expect(dialog).toContainText("Nobody can start a new reply")
  await expect(dialog).toContainText("Conversations are kept")
  await dialog.getByRole("button", { name: "Turn off" }).click()
  await expect(toggle(page, "Assistant")).not.toBeChecked()
  await expect(row(page, "Answers about the portal")).toContainText("On, but not working. The assistant is off.")
  await accessible(page)
  expect(sent).toEqual(["PUT assistant true 0", "PUT assistant_help true 0", "PUT assistant_help false 1", "PUT assistant_help true 2", "PUT assistant false 1"])
})

test("writing to buildings is asked about both ways, and says what it leaves", async ({ page }) => {
  const { sent } = await open(page, { settings: [setting("building_writes", { effects: { overrides_in_force: 2 } })] })
  const writes = toggle(page, "Writing to buildings")
  await writes.click()
  const on = page.getByRole("alertdialog", { name: "Turn on Writing to buildings?" })
  await expect(on).toContainText("Commands will reach real equipment")
  await accessible(page)
  await on.getByRole("button", { name: "Cancel" }).click()
  await expect(writes).not.toBeChecked()
  expect(sent).toEqual([])
  await writes.click()
  await on.getByRole("button", { name: "Turn on" }).click()
  await expect(writes).toBeChecked()

  await writes.click()
  const off = page.getByRole("alertdialog", { name: "Turn off Writing to buildings?" })
  await expect(off).toContainText("2 overrides are in force: the platform cannot put that equipment back on automatic")
  await expect(off).toContainText("The adapters that write are deployed again")
  await off.getByRole("button", { name: "Turn off" }).click()
  await expect(writes).not.toBeChecked()
  expect(sent).toEqual(["PUT building_writes true 0", "PUT building_writes false 1"])
})

test("without device adapters writing to buildings cannot be turned on", async ({ page }) => {
  await open(page, { settings: [setting("building_writes", { available: false, unavailable_reason: "adapters_not_installed" })] })
  await expect(toggle(page, "Writing to buildings")).toBeDisabled()
  await expect(row(page, "Writing to buildings")).toContainText("Cannot be turned on yet. Device adapters are not installed on this server.")
})

test("without a provider's key the assistant leads to where one is added, and back", async ({ page }) => {
  await open(page, { settings: [setting("assistant", { available: false, unavailable_reason: "no_provider_key" }), setting("assistant_help")] })
  await expect(toggle(page, "Assistant")).toBeDisabled()
  await expect(row(page, "Assistant")).toContainText("The assistant's provider has no key.")
  await accessible(page)
  await row(page, "Assistant").getByRole("link", { name: "AI assistant" }).click()
  await expect(page).toHaveURL(/\/settings\/assistant$/)
  const off = page.getByRole("alert").filter({ hasText: "The assistant is off" })
  await expect(off).toBeVisible()
  await off.getByRole("link", { name: "Platform features" }).click()
  await expect(page).toHaveURL(/\/settings\/features$/)
})

test("a platform administrator who is not a super administrator has no page", async ({ page }) => {
  await open(page, { superAdmin: false })
  await expect(page).toHaveURL(/\/organizations$/)
  await expect(page.getByRole("link", { name: "Platform features" })).toHaveCount(0)
})

const preferences = () => [
  setting("agents"),
  setting("platform_name", { value: "IoT OS", server_value: "IoT OS" }),
  setting("platform_url", { value: "https://www.example.com", server_value: "https://www.example.com" }),
  setting("agent_redirect_domains", { value: ["*"], server_value: ["*"] }),
  setting("map_style_url", { value: "", server_value: "" }),
]
const preference = (page: Page, name: string) => page.getByRole("listitem").filter({ has: page.getByRole("heading", { name, exact: true }) })

test("the platform's name is changed, and follows the server again", async ({ page }) => {
  const { sent } = await open(page, { settings: preferences() })
  await expect(page.getByRole("switch")).toHaveCount(1)
  await expect(preference(page, "Map style")).toContainText("The built-in map")
  await expect(preference(page, "Return addresses for AI agents")).toContainText("Any address")
  await accessible(page)

  await page.getByRole("button", { name: "Edit Platform name" }).click()
  const dialog = page.getByRole("dialog", { name: "Platform name" })
  await expect(dialog.getByRole("button", { name: "Save" })).toBeDisabled()
  await dialog.getByLabel("Name", { exact: true }).fill(" ")
  await dialog.getByRole("button", { name: "Save" }).click()
  await expect(dialog).toContainText("Enter a name.")
  await accessible(page)
  await dialog.getByLabel("Name", { exact: true }).fill("Northwind Cloud")
  await dialog.getByRole("button", { name: "Save" }).click()
  await expect(dialog).toHaveCount(0)
  await expect(preference(page, "Platform name")).toContainText("Northwind Cloud")
  await expect(preference(page, "Platform name")).toContainText("The server's value is IoT OS.")
  await expect(page.getByRole("switch", { name: "AI agents" })).toHaveCount(1)

  await page.getByRole("button", { name: "Use the server's value for Platform name" }).click()
  await expect(preference(page, "Platform name")).toContainText("Follows the server's value")
  await expect(preference(page, "Platform name")).not.toContainText("Northwind Cloud")
  expect(sent).toEqual(["PUT platform_name Northwind Cloud 0", "DELETE platform_name ?revision=1"])
})

test("an address that is refused stays in the form with the reason, and none is a choice", async ({ page }) => {
  const { sent } = await open(page, { settings: preferences() })
  await page.getByRole("button", { name: "Edit Website" }).click()
  const dialog = page.getByRole("dialog", { name: "Website" })
  await dialog.getByLabel("Address").fill("http://www.example.com")
  await dialog.getByRole("button", { name: "Save" }).click()
  await expect(dialog).toContainText("The address must start with https://.")
  await expect(dialog.getByLabel("Address")).toHaveValue("http://www.example.com")
  await dialog.getByRole("button", { name: "Cancel" }).click()
  await page.getByRole("alertdialog", { name: "Discard your change?" }).getByRole("button", { name: "Discard" }).click()
  await expect(preference(page, "Website")).toContainText("https://www.example.com")

  await page.getByRole("button", { name: "Edit Website" }).click()
  await dialog.getByLabel("Address").fill("")
  await dialog.getByRole("button", { name: "Save" }).click()
  await expect(preference(page, "Website")).toContainText("No link")
  await expect(preference(page, "Website")).toContainText("The server's value is https://www.example.com.")
  expect(sent).toEqual(["PUT platform_url http://www.example.com 0", "PUT platform_url  0"])
})

test("where agents may return to is narrowed to a list", async ({ page }) => {
  const { sent } = await open(page, { settings: preferences() })
  await page.getByRole("button", { name: "Edit Return addresses for AI agents" }).click()
  const dialog = page.getByRole("dialog", { name: "Return addresses for AI agents" })
  await expect(dialog.getByRole("radio", { name: /Any address/ })).toBeChecked()
  await dialog.getByRole("radio", { name: /Only these addresses/ }).click()
  await dialog.getByRole("button", { name: "Save" }).click()
  await expect(dialog).toContainText("Enter at least one address.")
  await dialog.getByLabel("Addresses", { exact: true }).fill("https://claude.ai\n\nhttp://localhost\n")
  await accessible(page)
  await dialog.getByRole("button", { name: "Save" }).click()
  await expect(preference(page, "Return addresses for AI agents")).toContainText("https://claude.ai, http://localhost")
  await expect(preference(page, "Return addresses for AI agents")).toContainText("The server's value is any address.")
  expect(sent).toEqual(["PUT agent_redirect_domains https://claude.ai,http://localhost 0"])
})

test("the sign-in page draws the name the platform answers, and the server's without an answer", async ({ page }) => {
  await page.route("**/sanctum/csrf-cookie", (route) => route.fulfill({ status: 204 }))
  await page.route("**/api/v1/me", (route) => json(route, { message: "Unauthenticated." }, 401))
  let status = 200
  await page.route("**/api/v1/platform", (route) => json(route, { data: { name: "Northwind Cloud", url: null, map_style_url: null } }, status))
  await page.goto("/login")
  await expect(page.getByText("Northwind Cloud")).toBeVisible()
  status = 503
  await page.reload()
  await expect(page.getByText("IoT OS", { exact: true }).first()).toBeVisible()
  await expect(page.getByText("Northwind Cloud")).toHaveCount(0)
})

const analytics = () => [
  setting("product_analytics", { available: false, unavailable_reason: "no_analytics_key" }),
  setting("platform_name", { value: "IoT OS", server_value: "IoT OS" }),
  setting("product_analytics_key", { value: "", server_value: "" }),
  setting("product_analytics_region", { value: "eu", server_value: "eu" }),
  setting("privacy_notice_url", { value: "", server_value: "" }),
]

test("product analytics is turned on once it has a key and a privacy notice", async ({ page }) => {
  const { sent } = await open(page, { settings: analytics() })
  const feature = row(page, "Product analytics")
  const panel = page.getByRole("region", { name: "Product analytics" })
  await expect(toggle(page, "Product analytics")).toBeDisabled()
  await expect(feature).toContainText("Cannot be turned on yet. There is no PostHog project key.")
  await expect(panel.getByRole("listitem")).toHaveCount(3)
  await expect(preference(page, "PostHog region")).toContainText("European Union")
  // It has no server value, so nothing speaks of one.
  await expect(feature).toContainText("Not changed yet.")
  await expect(panel).not.toContainText("server")
  await accessible(page)

  await page.getByRole("button", { name: "Edit PostHog project key" }).click()
  const key = page.getByRole("dialog", { name: "PostHog project key" })
  await key.getByLabel("Project key").fill("phc_Example0123456789")
  await accessible(page)
  await key.getByRole("button", { name: "Save" }).click()
  await expect(preference(page, "PostHog project key")).toContainText("phc_Example0123456789")
  await expect(feature).toContainText("There is no privacy notice's address.")

  await page.getByRole("button", { name: "Edit Privacy notice" }).click()
  const notice = page.getByRole("dialog", { name: "Privacy notice" })
  await expect(notice).toContainText("Leave it empty for no address.")
  await notice.getByLabel("Address").fill("https://www.example.com/privacy")
  await notice.getByRole("button", { name: "Save" }).click()

  await expect(toggle(page, "Product analytics")).toBeEnabled()
  await toggle(page, "Product analytics").click()
  const question = page.getByRole("alertdialog", { name: "Turn on Product analytics?" })
  await expect(question).toContainText("can turn it off for themselves")
  await accessible(page)
  await question.getByRole("button", { name: "Turn on" }).click()
  await expect(toggle(page, "Product analytics")).toBeChecked()
  await expect(feature).toContainText("Set here, changed by Platform Admin")
  await expect(page.getByRole("button", { name: /Use the server's value/ })).toHaveCount(0)

  await toggle(page, "Product analytics").click()
  await page.getByRole("alertdialog", { name: "Turn off Product analytics?" }).getByRole("button", { name: "Turn off" }).click()
  await expect(toggle(page, "Product analytics")).not.toBeChecked()
  expect(sent).toEqual([
    "PUT product_analytics_key phc_Example0123456789 0",
    "PUT privacy_notice_url https://www.example.com/privacy 0",
    "PUT product_analytics true 0",
    "PUT product_analytics false 1",
  ])
})

test("PostHog's region is chosen, and clearing the key says that product analytics stopped", async ({ page }) => {
  const settings = analytics()
  Object.assign(settings[0], { value: true, source: "saved", saved_value: true, revision: 1, available: true, unavailable_reason: null })
  Object.assign(settings[2], { value: "phc_Example0123456789", source: "saved", saved_value: "phc_Example0123456789", revision: 1 })
  Object.assign(settings[4], { value: "https://www.example.com/privacy", source: "saved", saved_value: "https://www.example.com/privacy", revision: 1 })
  const { sent } = await open(page, { settings })
  await page.getByRole("button", { name: "Edit PostHog region" }).click()
  const region = page.getByRole("dialog", { name: "PostHog region" })
  await expect(region.getByRole("radio", { name: /European Union/ })).toBeChecked()
  await expect(region.getByRole("button", { name: "Save" })).toBeDisabled()
  await region.getByRole("radio", { name: /United States/ }).click()
  await accessible(page)
  await region.getByRole("button", { name: "Save" }).click()
  await expect(preference(page, "PostHog region")).toContainText("United States")

  await page.getByRole("button", { name: "Edit PostHog project key" }).click()
  const key = page.getByRole("dialog", { name: "PostHog project key" })
  await key.getByLabel("Project key").fill("")
  await key.getByRole("button", { name: "Save" }).click()
  await expect(preference(page, "PostHog project key")).toContainText("No key")
  await expect(row(page, "Product analytics")).toContainText("On, but not working. There is no PostHog project key.")
  await expect(toggle(page, "Product analytics")).toBeEnabled()
  expect(sent).toEqual(["PUT product_analytics_region us 0", "PUT product_analytics_key  1"])
})
