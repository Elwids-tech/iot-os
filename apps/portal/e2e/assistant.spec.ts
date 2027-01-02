import { test, expect, type Page } from "@playwright/test"
import AxeBuilder from "@axe-core/playwright"
import { mockAssistant, mockRun, openAssistant, openConversation, type MockConversation } from "./assistant-mock"

// The one assistant (spec 045): the same conversation on its own page and beside any other.
const org = "08b842d4-dbe9-44b7-a82f-8409bf31401a"
const base = `/organizations/${org}`
const adapter = "20000000-0000-4000-8000-000000000001"
const profile = "50000000-0000-4000-8000-000000000001"
const ago = (minutes: number) => new Date(Date.now() - minutes * 60000).toISOString()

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
      device_profiles: { view: true, view_any: true, create: true, update: true, validate: true, publish: true },
      features: { device_adapters: true },
    },
  }
  await page.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname
    const json = (value: unknown) => route.fulfill({ contentType: "application/json", body: JSON.stringify(value) })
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
          generated_at: ago(0),
          devices: { total: 12, online: 9, offline: 2, stale: 0, unknown: 1 },
          alerts: {
            active: 1, unacknowledged: 1,
            latest_active: [
              { uuid: "a-1", workflow_name: "Cold room too warm", device_uuid: "d-1", device_name: "Cold room 2", acknowledged: false, activated_at: ago(42) },
            ],
          },
          automations: { active: 3, failed: 0, suspended: 0 },
          discovery: { pending: 3 },
        },
      })
    if (path.endsWith("/dag/node-types"))
      return json({ data: [{ type: "source.telemetry.v1", label: "Reading", category: "source", inputs: [], outputs: ["value"], config_schema: {} }, { type: "action.alert.v1", label: "Alert", category: "action", inputs: ["condition"], outputs: [], config_schema: {} }] })
    if (path.endsWith("/settings") && path.includes("automation")) return json({ data: { enabled: true, stopped: false } })
    if (path.endsWith(`/device-adapters/${adapter}`))
      return json({
        data: {
          uuid: adapter, name: "WM-200 water meters", draft_revision: 3, applied_revision_uuid: null, source: { type: "mqtt" },
          checklist: [
            { step: "type", state: "done", detail: "Water meter profile" },
            { step: "connect", state: "done", detail: null },
            { step: "samples", state: "attention", detail: "2 samples captured but not added" },
            { step: "decoder", state: "todo", detail: null },
            { step: "deploy", state: "todo", detail: null },
            { step: "activate", state: "todo", detail: null },
          ],
        },
      })
    return json({ data: [], meta: { total: 0, current_page: 1, last_page: 1 } })
  })
  return errors
}

const settled = (page: Page) => page.waitForFunction(() => document.getAnimations().every((animation) => animation.playState !== "running"))
const history = (): MockConversation[] => [
  { id: "c-today", title: "Where do I see alerts?", kind: "general", updated_at: ago(0), runs: [mockRun("r-1", "Where do I see alerts?", "Open **Alerts** in the side menu.")] },
  {
    id: "c-meters", title: "Water meters over MQTT", kind: "onboarding", adapter_uuid: adapter, updated_at: ago(60 * 24),
    runs: [mockRun("r-2", "We have new water meters.", "I drafted the decoder.")],
    detail: () => ({ target_name: "WM-200 water meters" }),
  },
  { id: "c-old", title: "Close the valve at night", kind: "automation", updated_at: ago(60 * 24 * 30), runs: [mockRun("r-3", "Close the valve at 22:00.", "Here is a draft.")] },
]

test("the assistant has a page of its own with every conversation, search, renaming and deleting", async ({ page }) => {
  const errors = await setup(page)
  const { requests } = await mockAssistant(page, { conversations: history() })
  await page.goto(`${base}/devices`)
  await page.getByRole("navigation", { name: "Workspace" }).getByRole("link", { name: "Assistant", exact: true }).click()
  await expect(page).toHaveURL(`${base}/assistant`)
  // On its own page there is no second one to open from the header.
  await expect(page.locator('[data-slot="page-header"]').first().getByRole("button", { name: "Assistant", exact: true })).toHaveCount(0)

  await expect(page.getByRole("heading", { name: "What can I help with?" })).toBeVisible()
  const now = page.getByRole("region", { name: "Right now in Acme" })
  await expect(now.getByRole("link")).toHaveCount(3)
  await expect(now.getByRole("link", { name: /Cold room too warm/ })).toHaveAttribute("href", `${base}/alerts/a-1`)
  await expect(now.getByRole("link", { name: /2 devices are offline/ })).toBeVisible()

  const list = page.getByRole("navigation", { name: "Conversations" })
  await expect(list.getByRole("region", { name: "Today" }).getByRole("button")).toHaveCount(1)
  await expect(list.getByRole("region", { name: "Yesterday" })).toContainText("Water meters over MQTT")
  await expect(list.getByRole("region", { name: "Older" })).toContainText("Close the valve at night")
  await settled(page)
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])

  // Search finds words from the messages too.
  await list.getByLabel("Search conversations").fill("decoder")
  await expect(list.getByRole("listitem")).toHaveCount(1)
  await list.getByRole("button", { name: /Water meters over MQTT/ }).click()
  await expect(page).toHaveURL(`${base}/assistant/c-meters`)
  const conversation = page.getByRole("region", { name: "Conversation" })
  await expect(conversation).toContainText("I drafted the decoder.")
  await expect(page.getByRole("link", { name: "Open WM-200 water meters" })).toBeVisible()
  // The adapter's own setup steps stand beside its conversation.
  const steps = page.getByRole("complementary", { name: "Setup steps" })
  await expect(steps).toContainText("2 samples captured but not added")
  await expect(steps.getByRole("link", { name: "Open the adapter page" })).toHaveAttribute("href", `${base}/device-adapters/${adapter}`)
  await list.getByLabel("Search conversations").fill("nothing like this")
  await expect(list.getByText("No conversation has these words.")).toBeVisible()
  await list.getByLabel("Search conversations").fill("")
  await settled(page)
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])

  await page.getByRole("button", { name: "Conversation actions" }).click()
  await page.getByRole("menuitem", { name: "Rename" }).click()
  await page.getByLabel("Name", { exact: true }).fill("Block C meters")
  await page.getByRole("dialog").getByRole("button", { name: "Rename" }).click()
  await expect(page.getByRole("heading", { name: "Block C meters" })).toBeVisible()
  await expect(list.getByRole("button", { name: /Block C meters/ })).toBeVisible()

  await page.getByRole("button", { name: "Conversation actions" }).click()
  await page.getByRole("menuitem", { name: "Delete" }).click()
  const confirm = page.getByRole("alertdialog", { name: "Delete this conversation?" })
  await expect(confirm).toContainText("are kept")
  await confirm.getByRole("button", { name: "Delete conversation" }).click()
  await expect(page).toHaveURL(`${base}/assistant`)
  await expect(list.getByRole("button", { name: /Block C meters/ })).toHaveCount(0)
  expect(requests.map((r) => `${r.method} ${r.path}`)).toEqual(["PATCH /conversations/c-meters", "DELETE /conversations/c-meters"])

  // The address of a conversation opens it, and Back returns to the one before.
  await page.goto(`${base}/assistant/c-old`)
  await expect(conversation).toContainText("Here is a draft.")
  await list.getByRole("button", { name: /Where do I see alerts/ }).click()
  await expect(conversation).toContainText("Open Alerts in the side menu.")
  await page.goBack()
  await expect(conversation).toContainText("Here is a draft.")
  expect(errors).toEqual([])
})

test("one conversation holds a question, a profile and an automation", async ({ page }) => {
  const errors = await setup(page)
  const answers = ["Profiles describe a kind of device.", "I need the model first.", "I drafted the automation."]
  const kinds = ["general", "profile", "automation"]
  const { requests } = await mockAssistant(page, {
    onMessage: (item, body) =>
      mockRun(`r-${item.runs!.length}`, body.text, answers[item.runs!.length], {
        subject_kind: kinds[item.runs!.length],
        created_at: new Date().toISOString(),
      }),
  })
  await page.goto(`${base}/assistant`)
  const box = page.getByLabel("Message the assistant")
  const conversation = page.getByRole("region", { name: "Conversation" })
  for (const [index, text] of ["What is a device profile?", "Make one for our tank sensors.", "Now email me when a tank is low."].entries()) {
    await box.fill(text)
    await box.press("Enter")
    await expect(conversation).toContainText(answers[index])
  }
  await expect(page).toHaveURL(`${base}/assistant/new-1`)
  expect(requests.filter((r) => r.path === "/conversations")).toHaveLength(1)
  const messages = requests.filter((r) => r.path === "/conversations/new-1/messages")
  expect(messages.map((r) => r.body.text)).toHaveLength(3)
  // Nobody chose an assistant: what a message is about is for the server to work out.
  expect(messages.every((r) => r.body.work === undefined)).toBe(true)
  expect(new Set(messages.map((r) => r.body.request_id)).size).toBe(3)
  for (const answer of answers) await expect(conversation).toContainText(answer)
  expect(errors).toEqual([])
})

test("a draft and a reply being written move between the full page and the panel", async ({ page }) => {
  const errors = await setup(page)
  let written = false
  const { requests } = await mockAssistant(page, {
    conversations: [
      ...history(),
      {
        id: "c-running", title: "Pump alarms", kind: "general", updated_at: ago(1),
        detail: () => ({ runs: [mockRun("r-9", "How do pump alarms work?", written ? "They open an alert." : null)] }),
      },
    ],
  })
  await page.goto(`${base}/devices`)
  const panel = await openConversation(page, "Pump alarms")
  await expect(panel.getByRole("button", { name: "Stop" })).toBeVisible()
  await panel.getByLabel("Message the assistant").fill("And who gets the email?")

  await panel.getByRole("button", { name: "Open full page" }).click()
  await expect(page).toHaveURL(`${base}/assistant/c-running`)
  await expect(panel).toBeHidden()
  // The closed panel stays in the page, hidden, and may still hold its own box: a role finds only what is shown.
  const box = page.getByRole("textbox", { name: "Message the assistant" })
  // The panel takes the name "Help" as the full page opens, and shows its own box until it has slid away.
  await expect(page.getByRole("complementary", { name: "Help" })).toBeHidden()
  await expect(box).toHaveCount(1)
  await expect(box).toHaveValue("And who gets the email?")
  await expect(page.getByRole("button", { name: "Stop" })).toBeVisible()

  // Dock goes back to the page the person came from.
  await page.getByRole("button", { name: "Dock beside the page" }).click()
  await expect(page).toHaveURL(`${base}/devices`)
  await expect(panel.getByLabel("Message the assistant")).toHaveValue("And who gets the email?")
  await expect(panel.getByRole("button", { name: "Stop" })).toBeVisible()
  written = true
  await expect(panel).toContainText("They open an alert.", { timeout: 15000 })
  await expect(panel.getByRole("button", { name: "Stop" })).toHaveCount(0)

  // Going to another page keeps it, and so does closing the panel.
  await page.getByRole("link", { name: "Alerts", exact: true }).click()
  await expect(panel).toContainText("They open an alert.")
  await panel.getByRole("button", { name: "Close assistant" }).click()
  await openAssistant(page)
  await expect(panel.getByLabel("Message the assistant")).toHaveValue("And who gets the email?")
  expect(requests).toEqual([])
  await settled(page)
  expect((await new AxeBuilder({ page }).include("aside").analyze()).violations).toEqual([])
  expect(errors).toEqual([])
})

test("a proposed automation goes to the open editor's draft, or opens one", async ({ page }) => {
  const errors = await setup(page)
  const proposed = {
    schema_version: 1,
    nodes: [{ id: "low", type: "action.alert.v1", position: { x: 80, y: 80 }, config: {} }],
    edges: [],
    bindings: [],
  }
  let before: Record<string, unknown> | undefined
  const { requests } = await mockAssistant(page, {
    onMessage: (item, body) => {
      before = body.draft ?? before
      item.detail = () => ({
        proposals: [
          {
            id: `p-${item.id}`, section: "automation", summary: "Alert when the tank is low.", status: "pending", draft_revision: null,
            content_hash: "h", changes: [{ operation: "upsert", values: { workflow: proposed } }],
            before: { name: "", ...before }, evidence: [], diagnostics: [], result: null, created_at: new Date().toISOString(),
          },
        ],
      })
      item.kind = "automation"
      return mockRun("r-1", body.text, "Here is a draft.", { subject_kind: "automation" })
    },
  })
  // Beside the editor: its unsaved draft goes along, and the proposal changes only that.
  await page.goto(`${base}/automation/new`)
  await page.getByLabel("Name", { exact: true }).fill("Tank level")
  const panel = await openAssistant(page)
  await expect(panel.getByText("Draft of Tank level")).toBeVisible()
  await panel.getByLabel("Message the assistant").fill("Tell me when the tank is low")
  await panel.getByLabel("Message the assistant").press("Enter")
  await expect(panel.getByText("Review the proposed workflow")).toBeVisible()
  expect(requests.find((r) => r.path.endsWith("/messages"))?.body.draft).toMatchObject({ name: "Tank level", draft_revision: null })
  const node = page.locator(".react-flow__node")
  await expect(node).toHaveCount(0)
  await panel.getByRole("button", { name: "Use this draft" }).click()
  await expect(node).toHaveCount(1)
  await expect(panel.getByRole("button", { name: "Added to draft" })).toBeDisabled()
  expect(requests.filter((r) => r.path.includes("decision"))).toEqual([])

  // From any other page the proposal opens in an editor, once.
  before = undefined
  await page.goto(`${base}/devices`)
  await openAssistant(page)
  await panel.getByLabel("Message the assistant").fill("Tell me when the tank is low")
  await panel.getByLabel("Message the assistant").press("Enter")
  await panel.getByRole("button", { name: "Open in the editor" }).click()
  await expect(page).toHaveURL(`${base}/automation/new`)
  await expect(node).toHaveCount(1)
  await expect(panel).toContainText("Here is a draft.")
  expect(errors).toEqual([])
})

test("work a person may not do is not offered, and says so when it was allowed before", async ({ page }) => {
  const errors = await setup(page)
  await mockAssistant(page, {
    kinds: { profile: false, automation: false },
    conversations: [
      {
        id: "c-1", title: "Tank profile", kind: "profile", profile_uuid: profile,
        runs: [mockRun("r-1", "Make a profile.", "I drafted it.")],
        detail: () => ({ subjects: [{ id: "s-1", kind: "profile", target: null, removed: false, allowed: false, state: null, last_used_at: ago(1) }] }),
      },
    ],
  })
  await page.goto(`${base}/assistant`)
  const tasks = page.getByRole("region", { name: "Or start with" })
  await expect(tasks.getByRole("button")).toHaveCount(2)
  await expect(tasks.getByRole("button", { name: /Onboard a device/ })).toBeVisible()
  await expect(tasks.getByRole("button", { name: /Ask how to use the portal/ })).toBeVisible()
  await page.getByRole("navigation", { name: "Conversations" }).getByRole("button", { name: /Tank profile/ }).click()
  await expect(page.getByRole("region", { name: "Conversation" })).toContainText("I drafted it.")
  await expect(page.getByText(/is no longer open to you/)).toBeVisible()

  await page.goto(`${base}/device-profiles`)
  const panel = await openAssistant(page)
  await expect(panel.getByRole("heading", { name: "What can I help with?" })).toBeVisible()
  await expect(panel.getByRole("button", { name: /Create a device profile|Build an automation/ })).toHaveCount(0)
  expect(errors).toEqual([])
})

test("switched off, it says so and keeps conversations readable", async ({ page }) => {
  const errors = await setup(page)
  await mockAssistant(page, { enabled: false, conversations: history() })
  await page.goto(`${base}/assistant`)
  await expect(page.getByText("Assistant unavailable")).toBeVisible()
  await expect(page.getByRole("region", { name: "Or start with" })).toHaveCount(0)
  // What is going on does not come from the assistant.
  await expect(page.getByRole("region", { name: "Right now in Acme" })).toBeVisible()
  await page.getByLabel("Message the assistant").fill("Hello?")
  await expect(page.getByRole("button", { name: "Send message" })).toBeDisabled()
  await page.getByRole("navigation", { name: "Conversations" }).getByRole("button", { name: /Where do I see alerts/ }).click()
  await expect(page.getByRole("region", { name: "Conversation" })).toContainText("Open Alerts in the side menu.")
  expect(errors).toEqual([])
})

test("on a phone the list and the conversation take turns and fit the screen", async ({ page }) => {
  const errors = await setup(page)
  await mockAssistant(page, { conversations: history() })
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto(`${base}/assistant`)
  await expect(page.getByRole("heading", { name: "What can I help with?" })).toBeVisible()
  const list = page.getByRole("navigation", { name: "Conversations" })
  await expect(list).toBeHidden()
  const fits = () => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)
  expect(await fits()).toBe(true)
  await settled(page)
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])

  await page.getByRole("button", { name: "All conversations" }).click()
  await expect(list).toBeVisible()
  await expect(page.getByLabel("Message the assistant")).toBeHidden()
  expect(await fits()).toBe(true)
  await list.getByRole("button", { name: /Water meters over MQTT/ }).click()
  await expect(list).toBeHidden()
  await expect(page.getByRole("region", { name: "Conversation" })).toContainText("I drafted the decoder.")
  // The message box stays on the screen, whatever the conversation's length.
  await expect(page.getByLabel("Message the assistant")).toBeInViewport({ ratio: 1 })
  expect(await fits()).toBe(true)
  await settled(page)
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])
  expect(errors).toEqual([])
})

test("proposed thresholds say whom they are for and are saved only by the person", async ({ page }) => {
  const errors = await setup(page)
  const item = {
    profile: { uuid: "p-1", name: "Cold room sensor", devices: 4 },
    device: { uuid: "d-1", name: "Cold room 2" },
    applies_to: null,
    parameter: { uuid: "r-1", key: "temperature", label: "Temperature", unit: "°C", kind: "numeric" },
    definition: {
      ranges: [
        { key: "r1", from: null, label: "Fine", level: "normal", alert: false },
        { key: "r2", from: 8, label: "Too warm", level: "critical", alert: false },
      ],
    },
    basis: "You said above 8 °C is too warm.",
    current: { profile: null, device: null },
  }
  let status = "pending"
  const sent: unknown[] = []
  await mockAssistant(page, {
    conversations: [
      {
        id: "c-limits",
        title: "Cold room limits",
        runs: [mockRun("r-9", "Cold room 2 is too warm above 8 °C.", "Here are the thresholds to review.")],
        detail: () => ({
          proposals: [
            {
              id: "t-1",
              section: "thresholds",
              summary: "Thresholds for Temperature",
              status,
              draft_revision: null,
              content_hash: "a".repeat(64),
              changes: { items: [item] },
              result: null,
              created_at: ago(1),
            },
          ],
        }),
      },
    ],
    decide: (_path, body) => {
      sent.push(body)
      status = "applied"
      return { result: { saved: [] }, run: null, notice: null }
    },
  })
  await page.goto(`${base}/assistant/c-limits`)

  const card = page.getByRole("group", { name: "Thresholds for Temperature" })
  await expect(card.getByRole("region", { name: "Temperature (°C)" })).toContainText("from 8 °C · Critical")
  await expect(card).toContainText("below 8 °C · Normal")
  await expect(card).toContainText("Based on: You said above 8 °C is too warm.")
  await expect(card.getByRole("button", { name: "Save thresholds" })).toBeDisabled()
  await settled(page)
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])

  await card.getByRole("radio", { name: "Only Cold room 2" }).check()
  await card.getByRole("button", { name: "Save thresholds" }).click()
  await expect(page.getByText("Saved thresholds for Temperature")).toBeVisible()
  expect(sent).toMatchObject([{ decision: "approve", scope: "device", content_hash: "a".repeat(64) }])
  expect(errors).toEqual([])
})

// What the person's own agent prepared over MCP (ADR-078): it waits here also while the
// portal's assistant is off, and nobody asked it here.
test("what a person's own agent prepared waits for them, with the assistant off", async ({ page }) => {
  const errors = await setup(page)
  const decided: string[] = []
  const mock = await mockAssistant(page, {
    enabled: false,
    conversations: [
      {
        id: "c-agent", title: "Prepared by Claude", kind: "profile",
        runs: [mockRun("r-agent", "", null, { status: "completed", agent: "Claude" })],
        detail: () => ({
          proposals: [
            {
              id: "p-agent", section: "identity", summary: "A profile for zone boxes", status: decided.length ? "applied" : "pending",
              draft_revision: null, content_hash: "b".repeat(64), before: {}, evidence: [], diagnostics: [], result: null, created_at: ago(4),
              changes: [{ operation: "upsert", uuid: null, values: { name: "Zone box", code: "zone-box" } }],
            },
          ],
        }),
      },
    ],
    decide: (path) => {
      decided.push(path)
      return { result: { profile_uuid: profile, draft_revision: 1, profile_name: "Zone box" }, run: null, notice: null }
    },
  })
  await page.goto(`${base}/assistant/c-agent`)
  const talk = page.getByRole("region", { name: "Conversation" })
  await expect(talk.getByText("Claude prepared this. Nothing is saved until you approve it.")).toBeVisible()
  await expect(talk.getByText("No response text.")).toHaveCount(0)
  await expect(talk.getByText("Zone box").first()).toBeVisible()
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])
  await talk.getByRole("button", { name: "Review section" }).click()
  await page.getByRole("dialog").getByRole("button", { name: /^(Approve|Save)/ }).click()
  await expect.poll(() => decided).toEqual(["/conversations/c-agent/proposals/p-agent/decision"])
  expect(mock.requests).toHaveLength(1)
  expect(errors).toEqual([])
})
