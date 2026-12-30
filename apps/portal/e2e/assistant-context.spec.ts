import { test, expect, type Page } from "@playwright/test"
import AxeBuilder from "@axe-core/playwright"
import { mockAssistant, mockRun, openAssistant, openConversation, type MockConversation } from "./assistant-mock"

// What the assistant sees of the page beside it, and the organization's switch for looking
// up readings (spec 045, FR-009 to FR-015).
const org = "08b842d4-dbe9-44b7-a82f-8409bf31401a"
const base = `/organizations/${org}`
const pump = (n: number) => `1111111${n}-1111-4111-8111-111111111111`
const dashboard = "77777777-7777-4777-8777-777777777777"
const automation = "66666666-6666-4666-8666-666666666666"
const place = "99999999-9999-4999-8999-999999999991"
const ago = (minutes: number) => new Date(Date.now() - minutes * 60000).toISOString()

const device = (n: number) => ({
  uuid: pump(n), code: `pump-${n}`, name: `Pump ${n}`, serial_number: null, description: null, lifecycle: "active", presence: "offline",
  deployment_status: "applied", draft_revision: 1, deployment_generation: 1, state_revision: 1, desired_configuration_uuid: null,
  applied_configuration_uuid: null, last_applied_configuration_uuid: null, diagnostic: null, last_seen_at: ago(90), operation: null,
  candidate: null, profile: null,
})

async function setup(page: Page) {
  const errors: string[] = []
  page.on("pageerror", (error) => errors.push(error.message))
  page.on("console", (message) => {
    if (message.type() === "error" && !message.text().includes("Failed to load resource")) errors.push(message.text())
  })
  const context = {
    uuid: org, name: "Acme", slug: "acme",
    capabilities: {
      devices: { view: true, manage: true, command: true, activate: true, connections: true },
      dashboards: { view: true, create: true, manage: true },
      features: { device_adapters: true },
    },
  }
  await page.route("**/api/**", async (route) => {
    const url = new URL(route.request().url())
    const path = url.pathname
    const json = (value: unknown) => route.fulfill({ contentType: "application/json", body: JSON.stringify(value) })
    const listed = (data: unknown[]) => json({ data, meta: { total: data.length, current_page: 1, last_page: 1 } })
    if (path === "/api/v1/me")
      return json({
        data: {
          id: 1, name: "Operator", email: "operator@example.test", email_verified_at: "2026-01-01",
          capabilities: { platform_administration: false }, organizations: [context],
        },
      })
    if (path.endsWith("/context")) return json({ data: context })
    if (path.endsWith("/overview"))
      return json({
        data: {
          generated_at: ago(0), devices: { total: 3, online: 0, offline: 3, stale: 0, unknown: 0 },
          alerts: { active: 0, unacknowledged: 0, latest_active: [] }, automations: { active: 0, failed: 0, suspended: 0 }, discovery: { pending: 0 },
        },
      })
    if (path.endsWith("/device-adapters"))
      return json({
        data: [
          { uuid: "a-1", name: "Meter webhook", source_state: { state: "rejecting", label: "Rejecting deliveries", detail: null }, source: { type: "http" } },
          { uuid: "a-2", name: "Quiet source", source_state: { state: "idle", label: "Idle", detail: null }, source: { type: "http" } },
        ],
        tenant: null, capabilities: { manage: true, connections: true },
      })
    if (path.endsWith("/devices")) {
      const words = url.searchParams.get("search")?.toLowerCase() ?? ""
      return listed(url.searchParams.get("lifecycle") === "archived" ? [] : [1, 2, 3].map(device).filter((one) => one.name.toLowerCase().includes(words)))
    }
    if (path.includes("/entities")) return listed([{ uuid: place, name: "Pump house", path: "Plant A / Pump house" }].filter((one) => one.name.toLowerCase().includes(url.searchParams.get("q")?.toLowerCase() ?? "")))
    if (path.endsWith("/dashboards")) return json({ data: [{ uuid: dashboard, name: "Pump overview" }] })
    if (path.endsWith("/workflows")) {
      const words = url.searchParams.get("search")?.toLowerCase() ?? ""
      return listed([{ uuid: automation, name: "Pump overheating" }].filter((one) => one.name.toLowerCase().includes(words)))
    }
    return listed([])
  })
  return errors
}

const settled = (page: Page) => page.waitForFunction(() => document.getAnimations().every((animation) => animation.playState !== "running"))
const answered = (_: MockConversation, body: { text: string }) => mockRun(`r-${body.text}`, body.text, "Their gateway is offline.")
const on = () => ({ enabled: true, may_change: true })

test("what is ticked and filtered goes with a message, in words, and a part can be left out", async ({ page }) => {
  const errors = await setup(page)
  const { requests } = await mockAssistant(page, { readings: on(), onMessage: answered })
  await page.goto(`${base}/devices?status=offline`)
  await page.getByRole("checkbox", { name: /Pump 1/ }).check()
  await page.getByRole("checkbox", { name: /Pump 2/ }).check()
  const panel = await openAssistant(page)
  const line = panel.getByRole("button", { name: /^Sees/ })
  await expect(line).toHaveText("Sees Pump 1 and Pump 2 (ticked) · filtered by status")
  await line.click()
  const what = page.getByRole("dialog", { name: "What the assistant sees" })
  await expect(what.getByRole("listitem")).toHaveText([/Pump 1.*Device, ticked/, /Pump 2.*Device, ticked/, /Offline.*Filter: Status/])
  await settled(page)
  expect((await new AxeBuilder({ page }).include('[data-slot="popover-content"]').analyze()).violations).toEqual([])
  await what.getByRole("button", { name: "Leave out Pump 2" }).click()
  await what.getByRole("button", { name: "Leave out Offline" }).click()
  await page.keyboard.press("Escape")
  await expect(line).toHaveText("Sees Pump 1 (ticked)")

  await panel.getByLabel("Message the assistant").fill("Why is this offline?")
  await panel.getByRole("button", { name: "Send message" }).click()
  await expect(panel).toContainText("Their gateway is offline.")
  const sent = requests.find((one) => one.path.endsWith("/messages"))!
  expect(sent.body.page_context).toEqual({ page: "devices", selected: [{ kind: "device", uuid: pump(1) }], selected_total: 1, can_show: ["reports"] })
  // It stays left out for the rest of this conversation.
  await expect(line).toHaveText("Sees Pump 1 (ticked)")
  expect(errors).toEqual([])
})

test("sharing the page stops for the conversation and can start again", async ({ page }) => {
  const errors = await setup(page)
  const { requests, conversations } = await mockAssistant(page, { readings: on(), onMessage: answered })
  await page.goto(`${base}/devices`)
  await page.getByRole("checkbox", { name: /Pump 1/ }).check()
  const panel = await openAssistant(page)
  await panel.getByRole("button", { name: /^Sees/ }).click()
  await page.getByRole("button", { name: "Stop sharing this page" }).click()
  await expect(panel).toContainText("Not sharing this page.")

  // Before the conversation exists the choice waits, and is saved ahead of its first message.
  await panel.getByLabel("Message the assistant").fill("Why are these offline?")
  await panel.getByRole("button", { name: "Send message" }).click()
  await expect(panel).toContainText("Their gateway is offline.")
  expect(requests.map((one) => one.method + (one.body.share_page === false ? " stop" : ""))).toEqual(["POST", "PATCH stop", "POST"])
  expect(requests.at(-1)!.body.page_context).toEqual({ page: "devices", can_show: ["reports"] })
  expect(conversations[0].share_page).toBe(false)
  await expect(panel).toContainText("Not sharing this page.")

  await panel.getByRole("button", { name: "Share this page" }).click()
  await expect(panel.getByRole("button", { name: /^Sees/ })).toContainText("Pump 1")
  await expect.poll(() => conversations[0].share_page).toBe(true)
  expect(errors).toEqual([])
})

test("typing @ names a device, an automation or anything else, also when the page is not shared", async ({ page }) => {
  const errors = await setup(page)
  const { requests } = await mockAssistant(page, {
    conversations: [{ id: "c-1", title: "Pumps", share_page: false, runs: [] }],
    readings: on(),
    onMessage: answered,
  })
  await page.goto(`${base}/devices`)
  const panel = await openConversation(page, "Pumps")
  await expect(panel).toContainText("Not sharing this page.")
  const box = panel.getByLabel("Message the assistant")
  const names = page.getByRole("listbox", { name: "What to name in the message" })

  // Everything there is, by kind. The arrows and Enter choose, and the box keeps the focus.
  await box.pressSequentially("Why did @")
  await expect(names.getByRole("group")).toHaveCount(5)
  await expect(names.getByRole("group", { name: "Places" })).toContainText("Pump house")
  await settled(page)
  expect((await new AxeBuilder({ page }).include('[data-slot="popover-content"]').analyze()).violations.map((one) => one.id)).toEqual([])
  await box.pressSequentially("overheat")
  await expect(names.getByRole("option")).toHaveText(["Pump overheating"])
  await box.press("Enter")
  await expect(box).toHaveValue("Why did @Pump overheating ")
  await expect(names).toHaveCount(0)
  await expect(box).toBeFocused()

  await box.pressSequentially("start for @pump")
  await expect(names.getByRole("option", { name: "Pump 3" })).toBeVisible()
  await expect(names.getByRole("option", { selected: true })).toHaveText(/Pump 1/)
  await box.press("ArrowDown")
  await box.press("ArrowDown")
  await expect(names.getByRole("option", { selected: true })).toHaveText(/Pump 3/)
  await box.press("Tab")
  await box.pressSequentially("in @pump h")
  await names.getByRole("option", { name: "Pump house" }).click()
  await expect(box).toHaveValue("Why did @Pump overheating start for @Pump 3 in @Pump house ")

  // Each has its colour. Backspace takes the whole name, and an edited one is only words.
  const tags = panel.locator("mark")
  await expect(tags).toHaveText(["@Pump overheating", "@Pump 3", "@Pump house"])
  await box.press("Backspace")
  await box.press("Backspace")
  await expect(box).toHaveValue("Why did @Pump overheating start for @Pump 3 in ")
  await expect(tags).toHaveText(["@Pump overheating", "@Pump 3"])
  await box.pressSequentially("@pump h")
  // Escape closes the list, not the assistant.
  await expect(names).toBeVisible()
  await box.press("Escape")
  await expect(names).toHaveCount(0)
  await expect(box).toBeVisible()
  await expect(tags).toHaveCount(2)

  // The button is for those who do not know the key.
  await panel.getByRole("button", { name: "Name a device, an automation or anything else" }).click()
  await box.pressSequentially("overview")
  await box.press("Enter")
  await expect(tags).toHaveText(["@Pump overheating", "@Pump 3", "@Pump overview"])
  await box.press("Enter")
  await expect(panel).toContainText("Their gateway is offline.")
  expect(requests.find((one) => one.path.endsWith("/messages"))!.body).toMatchObject({
    text: "Why did @Pump overheating start for @Pump 3 in @pump h @Pump overview",
    page_context: { page: "devices", mentions: [{ kind: "automation", uuid: automation }, { kind: "device", uuid: pump(3) }, { kind: "dashboard", uuid: dashboard }] },
  })
  expect(errors).toEqual([])
})

test("@ in an address or before other words sends as it is", async ({ page }) => {
  await setup(page)
  const { requests } = await mockAssistant(page, { conversations: [{ id: "c-1", title: "Pumps", runs: [] }], readings: on(), onMessage: answered })
  await page.goto(`${base}/devices`)
  const panel = await openConversation(page, "Pumps")
  const box = panel.getByLabel("Message the assistant")
  const names = page.getByRole("listbox", { name: "What to name in the message" })
  await box.pressSequentially("Mail ops@example.com")
  await expect(names).toHaveCount(0)
  await box.pressSequentially(" at @nothing like it")
  await expect(names).toHaveCount(0)
  await box.press("Enter")
  await expect(panel).toContainText("Their gateway is offline.")
  expect(requests.find((one) => one.path.endsWith("/messages"))!.body.text).toBe("Mail ops@example.com at @nothing like it")

  // Enter is not lost when it comes before the answer that nothing has that name.
  await box.pressSequentially("Who is @nobody")
  await box.press("Enter")
  await expect.poll(() => requests.filter((one) => one.path.endsWith("/messages")).map((one) => one.body.text)).toHaveLength(2)
  await expect(box).toHaveValue("")
})

test("only what is really there gets a tag, also when its name is written by hand", async ({ page }) => {
  const errors = await setup(page)
  const { requests } = await mockAssistant(page, {
    conversations: [
      {
        id: "c-1", title: "Pumps",
        runs: [
          mockRun("r-1", "Is @Pump 1 near @Pump 9?", "It is online.", {
            page_context: { page: { key: "devices", title: "Devices" }, mentions: [{ kind: "device", uuid: pump(1), name: "Pump 1" }] },
          }),
        ],
      },
    ],
    readings: on(), onMessage: answered,
  })
  await page.goto(`${base}/devices`)
  const panel = await openConversation(page, "Pumps")
  // In a sent message the tag opens what it names, and is not said again under it.
  const tag = panel.getByRole("link", { name: "Pump 1" })
  await expect(tag).toHaveAttribute("href", `${base}/devices/${pump(1)}`)
  await expect(panel.getByText("near @Pump 9?")).toBeVisible()
  await expect(panel.getByText("Pump 1", { exact: true })).toHaveCount(1)
  await settled(page)
  expect((await new AxeBuilder({ page }).include('[data-slot="bubble"]').analyze()).violations.map((one) => one.id)).toEqual([])

  const box = panel.getByLabel("Message the assistant")
  const tags = panel.locator("mark")
  await box.fill("Compare @pump 2 with @nobody")
  await expect(tags).toHaveText(["@Pump 2"])
  await expect(box).toHaveValue("Compare @Pump 2 with @nobody")
  // One letter more, and it is another name.
  await box.press("Home")
  for (let i = 0; i < "Compare @Pump 2".length; i++) await box.press("ArrowRight")
  await box.press("7")
  await expect(tags).toHaveCount(0)
  await box.press("Backspace")
  await expect(tags).toHaveText(["@Pump 2"])
  await panel.getByRole("button", { name: "Send message" }).click()
  await expect(panel).toContainText("Their gateway is offline.")
  expect(requests.find((one) => one.path.endsWith("/messages"))!.body).toMatchObject({
    text: "Compare @Pump 2 with @nobody",
    page_context: { mentions: [{ kind: "device", uuid: pump(2) }] },
  })
  expect(errors).toEqual([])
})

test("while readings may not go to the provider, filters are not said to be seen", async ({ page }) => {
  await setup(page)
  await mockAssistant(page)
  await page.goto(`${base}/devices?status=offline`)
  const panel = await openAssistant(page)
  await expect(panel.getByRole("button", { name: "Sees which page you are on" })).toBeVisible()
  await page.getByRole("checkbox", { name: /Pump 1/ }).check()
  await expect(panel.getByRole("button", { name: "Sees Pump 1 (ticked)" })).toBeVisible()
})

test("an answer says which devices, reading and period it used", async ({ page }) => {
  const errors = await setup(page)
  const health = { tool: "get_device_health", devices: [{ uuid: pump(1), name: "Pump 1" }], devices_total: 1 }
  await mockAssistant(page, {
    conversations: [
      {
        id: "c-1", title: "Pumps",
        runs: [
          mockRun("r-1", "Why is it offline?", "Pump 1 was last seen 90 minutes ago.", {
            page_context: { page: { key: "devices", title: "Devices" }, selected: [{ kind: "device", uuid: pump(1), name: "Pump 1" }], selected_total: 35 },
            used: [
              health, health,
              {
                tool: "get_measurements", devices: [{ uuid: pump(1), name: "Pump 1" }], devices_total: 1, reading: { uuid: "p-1", name: "Energy", unit: "kWh" },
                from: "2026-12-01T00:00:00Z", to: "2026-12-08T00:00:00Z", kind: "increase", bucket: "1d", points: 7,
              },
            ],
          }),
          mockRun("r-2", "Thanks", "You are welcome."),
        ],
      },
    ],
    readings: on(),
  })
  await page.goto(`${base}/devices`)
  const panel = await openConversation(page, "Pumps")
  await expect(panel).toContainText("35 devices")
  // Only the answer that looked something up says so.
  await expect(panel.getByText("What this used")).toHaveCount(1)
  await panel.getByText("What this used").click()
  const used = panel.locator("details").getByRole("listitem")
  await expect(used).toHaveText([/State and latest readings\s*Pump 1$/, /Increase of Energy \(kWh\) for each day\s*Pump 1 · .* to .* · 7 values/])
  await settled(page)
  expect((await new AxeBuilder({ page }).include("aside").analyze()).violations).toEqual([])
  expect(errors).toEqual([])
})

test("an administrator lets the assistant look up readings, with the provider named first", async ({ page }) => {
  const errors = await setup(page)
  const { requests } = await mockAssistant(page, { readings: { enabled: false, may_change: true } })
  await page.goto(`${base}/settings/general`)
  await page.getByRole("link", { name: "AI apps" }).click()
  const allow = page.getByRole("switch", { name: "Let the assistant look up readings, states and alerts" })
  await expect(allow).not.toBeChecked()
  await expect(page.getByText(/sends what it finds to OpenAI/)).toBeVisible()
  await settled(page)
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])
  await allow.click()
  await expect(allow).toBeChecked()
  // This deployment lets no apps connect, so there is nothing about them.
  await expect(page.getByText("Your connections")).toHaveCount(0)
  expect(requests).toEqual([{ method: "PUT", path: "/readings", body: { enabled: true } }])
  expect(errors).toEqual([])
})

test("someone who may not change the switch reads who can", async ({ page }) => {
  await setup(page)
  await mockAssistant(page)
  await page.goto(`${base}/settings/ai-apps`)
  await expect(page.getByText("The assistant does not look up readings, states or alerts. An organization administrator can switch it on.")).toBeVisible()
  await expect(page.getByRole("switch")).toHaveCount(0)
})

test("the start page names a data source that is not receiving", async ({ page }) => {
  const errors = await setup(page)
  await mockAssistant(page, { readings: on() })
  await page.goto(`${base}/assistant`)
  const now = page.getByRole("region", { name: "Right now in Acme" })
  await expect(now.getByRole("link", { name: /Meter webhook is not receiving as it should/ })).toHaveAttribute("href", `${base}/device-adapters/a-1`)
  await expect(now).toContainText("Rejecting deliveries")
  await expect(now).not.toContainText("Quiet source")
  // On its own page there is no page beside it to see.
  await expect(page.getByText(/^Sees/)).toHaveCount(0)
  expect(errors).toEqual([])
})
