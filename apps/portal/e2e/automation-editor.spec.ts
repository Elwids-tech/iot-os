import { test, expect, type Page } from "@playwright/test"
import AxeBuilder from "@axe-core/playwright"

// The automation editor against a mocked API: muting an alert from its node (spec 047), and the keyboard.
const org = "28b842d4-dbe9-44b7-a82f-8409bf31401a"
const flow = "28b842d4-dbe9-44b7-a82f-8409bf314a01"
const base = `/organizations/${org}/automation`

type Mute = { muted_at: string; muted_until: string | null; muted_by: { user_id: number; name: string } } | null
const until = (minutes?: number): Mute => ({
  muted_at: new Date().toISOString(),
  muted_until: minutes ? new Date(Date.now() + minutes * 60_000).toISOString() : null,
  muted_by: { user_id: 1, name: "Operator" },
})
const type = (name: string, label: string, inputs: object, outputs: object, config_schema: object = {}) => ({
  type: name, label, inputs, outputs, config_schema, stateful: false, permissions: [], simulation: true,
})

async function setup(page: Page, { mute = null as Mute, activate = true, refuse = false } = {}) {
  const state = { mute, sent: [] as unknown[], writes: [] as string[], errors: [] as string[] }
  page.on("pageerror", (error) => state.errors.push(error.message))
  page.on("console", (message) => {
    if (message.type() === "error" && !message.text().includes("Failed to load resource")) state.errors.push(message.text())
  })
  const context = {
    uuid: org, name: "Cold Store", slug: "cold-store",
    capabilities: {
      manage_administration: false,
      devices: { view: true, manage: true, connections: true, activate: true, command: true },
      automation: { view: true, manage: true, activate },
      features: {},
    },
  }
  const automation = () => ({
    uuid: flow, name: "Cold room", draft_revision: 2, definition_hash: "a", layout: null, layout_revision: 0,
    deployment_generation: 0, deployment_status: "draft", archived_at: null, moved_to: null, commands_held: null, alert_mute: state.mute,
  })
  await page.route("**/api/**", async (route) => {
    const request = route.request(), path = new URL(request.url()).pathname
    const json = (body: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) })
    if (request.method() !== "GET") state.writes.push(`${request.method()} ${path.split("/").pop()}`)
    if (path === "/api/v1/me")
      return json({ data: { id: 1, name: "Operator", email: "operator@example.test", email_verified_at: "2026-01-01", capabilities: { platform_administration: false }, organizations: [context] } })
    if (path.endsWith("/context")) return json({ data: context })
    if (path.endsWith("/dag/settings")) return json({ data: { enabled: true, stopped: false, revision: 1 } })
    if (path.endsWith("/dag/node-types"))
      return json({ data: [
        type("source.schedule.v1", "Schedule", {}, { out: "boolean" }),
        type("action.alert.v1", "Alert", { in: "boolean" }, {}),
        type("action.event.v1", "Event", { in: "boolean" }, {}, {
          cooldown_seconds: { type: "number", required: true, minimum: 1, maximum: 86400 }, name: { type: "string", required: true },
        }),
        type("compare.v1", "Compare", { in: "number" }, { out: "boolean" }, {
          operator: { type: "string", required: true, enum: ["gt", "gte", "lt", "lte", "eq"] }, value: { type: "number", required: true },
        }),
      ] })
    if (path.endsWith("/alert-mute")) {
      const body = request.postDataJSON()
      state.sent.push(body)
      if (refuse) return json({ message: "The automation is archived." }, 409)
      state.mute = body.muted ? until(body.minutes) : null
      return json({ data: state.mute })
    }
    if (path.endsWith("/workflows/dag"))
      return json({ data: [{ ...automation(), triggers: [], last_deployment: null, last_issue: null }], meta: { current_page: 1, last_page: 1, total: 1, archived_count: 0 } })
    if (path.endsWith(`/workflows/${flow}`))
      return json({ data: { ...automation(), workflow: {
        schema_version: "automation-workflow.v2", bindings: [],
        nodes: [
          { id: "when", type: "source.schedule.v1", config: {} },
          { id: "tell", type: "action.alert.v1", config: { title: "Cold room is warm", severity: "warning" } },
          { id: "note", type: "action.event.v1", config: {} },
        ],
        edges: [
          { source: "when", source_port: "out", target: "tell", target_port: "in" },
          { source: "when", source_port: "out", target: "note", target_port: "in" },
        ],
      } } })
    return json({ data: [], meta: { current_page: 1, last_page: 1, total: 0, unread: 0 } })
  })
  return state
}

const axe = async (page: Page, within = "body") => {
  await page.evaluate(() => Promise.all(document.getAnimations().map((a) => a.finished.catch(() => undefined))))
  expect((await new AxeBuilder({ page }).include(within).withTags(["wcag2a", "wcag2aa"]).analyze()).violations).toEqual([])
}

test("the bell on the alert node mutes and unmutes at once, keeping unsaved edits", async ({ page }) => {
  const state = await setup(page)
  await page.goto(`${base}/${flow}`)
  const node = page.locator('.react-flow__node[data-id="tell"]')
  await expect(node).toBeVisible()
  await expect(page.locator('.react-flow__node[data-id="note"]').getByRole("button", { name: /mute/i })).toHaveCount(0)

  // An unsaved edit, which muting must leave alone.
  const name = page.getByRole("textbox", { name: "Name", exact: true })
  await name.fill("Cold room, renamed")

  await node.getByRole("button", { name: "Mute this alert" }).click()
  await expect(page.getByRole("menu")).toContainText("The alert still shows under Alerts")
  // An open menu hides the page behind it, whose controls it also keeps focus from.
  await axe(page, '[role="menu"]')
  // The keys that delete a node belong to the canvas, not to the menu over it.
  await page.keyboard.press("Delete")
  await page.getByRole("menuitem", { name: "For 1 hour" }).click()
  await expect(node.getByText(/^Muted until (.+ )?\d\d:\d\d$/)).toBeVisible()
  expect(state.sent).toEqual([{ muted: true, minutes: 60 }])
  await axe(page)

  await node.getByRole("button", { name: /^Alert muted until/ }).click()
  await page.getByRole("menuitem", { name: "Until I unmute" }).click()
  await expect(node.getByText("Muted", { exact: true })).toBeVisible()
  // With the keyboard alone.
  await node.getByRole("button", { name: /^Alert muted/ }).focus()
  await page.keyboard.press("Enter")
  await expect(page.getByRole("menuitem", { name: "Unmute", exact: true })).toBeFocused()
  await page.keyboard.press("Enter")
  await expect(node.getByRole("button", { name: "Mute this alert" })).toBeVisible()
  await expect(node.getByText(/Muted/)).toHaveCount(0)

  expect(state.sent.slice(1)).toEqual([{ muted: true }, { muted: false }])
  expect(state.writes).toEqual(["PUT alert-mute", "PUT alert-mute", "PUT alert-mute"])
  await expect(name).toHaveValue("Cold room, renamed")
  await expect(page.locator(".react-flow__node")).toHaveCount(3)
  // The bell neither selects the node nor opens its settings.
  await expect(page.locator('.workflow-node[data-selected="true"]')).toHaveCount(0)
  expect(state.errors).toEqual([])
})

test("somebody who may not activate sees the mute without the bell, and the list shows it", async ({ page }) => {
  const state = await setup(page, { mute: until(), activate: false })
  await page.goto(`${base}/${flow}`)
  const node = page.locator('.react-flow__node[data-id="tell"]')
  await expect(node.getByText("Muted", { exact: true })).toBeVisible()
  await expect(node.getByRole("button", { name: /mute/i })).toHaveCount(0)
  await page.goto(base)
  await expect(page.getByRole("row", { name: /Cold room/ }).getByText("Alert muted")).toBeVisible()
  await axe(page)
  expect(state.errors).toEqual([])
})

test("a refused mute says why and changes nothing", async ({ page }) => {
  await setup(page, { refuse: true })
  await page.goto(`${base}/${flow}`)
  const node = page.locator('.react-flow__node[data-id="tell"]')
  await node.getByRole("button", { name: "Mute this alert" }).click()
  await page.getByRole("menuitem", { name: "Until I unmute" }).click()
  await expect(page.getByText("The automation is archived.")).toBeVisible()
  await expect(node.getByRole("button", { name: "Mute this alert" })).toBeVisible()
})

test("nodes are connected and changes undone from the keyboard", async ({ page }) => {
  const state = await setup(page)
  await page.goto(`${base}/${flow}`)
  const edges = page.locator(".react-flow__edge")
  await expect(edges).toHaveCount(2)
  await expect(page.getByText("keyboard editing")).toHaveCount(0)

  // A connection is removed with Delete, and comes back.
  const toNote = page.getByRole("group", { name: "Connection from when to note" })
  await toNote.focus()
  await page.keyboard.press("Enter")
  await page.keyboard.press("Delete")
  await expect(edges).toHaveCount(1)
  await page.keyboard.press("Control+z")
  await expect(edges).toHaveCount(2)
  await page.keyboard.press("Control+Shift+z")
  await expect(edges).toHaveCount(1)
  await page.keyboard.press("Meta+z")
  await expect(edges).toHaveCount(2)
  await page.keyboard.press("Control+y")
  await expect(edges).toHaveCount(1)

  // Joined again port to port, without selecting a node on the way.
  await page.getByRole("button", { name: /^When: output out/ }).focus()
  await page.keyboard.press("Enter")
  await page.getByRole("button", { name: /^Note: input in/ }).focus()
  await page.keyboard.press("Enter")
  await expect(toNote).toBeAttached()
  await expect(edges).toHaveCount(2)
  await expect(page.locator('.workflow-node[data-selected="true"]')).toHaveCount(0)

  // In a text field the keys are the field's own.
  await page.getByRole("textbox", { name: "Name", exact: true }).focus()
  await page.keyboard.press("Control+z")
  await expect(edges).toHaveCount(2)

  // The expanded editor is a dialog, and undoes too.
  await page.getByRole("button", { name: "Expand editor" }).click()
  await expect(page.getByRole("dialog")).toBeVisible()
  await page.keyboard.press("Control+z")
  await expect(page.getByRole("dialog").locator(".react-flow__edge")).toHaveCount(1)
  await page.keyboard.press("Escape")
  await expect(page.getByRole("dialog")).toHaveCount(0)
  await axe(page)
  expect(state.errors).toEqual([])
})

test("node groups fold and stay folded, and the editor fills the page", async ({ page }) => {
  const state = await setup(page)
  await page.setViewportSize({ width: 1440, height: 1200 })
  await page.goto(`${base}/${flow}`)
  const group = page.getByRole("button", { name: "Actions", exact: true })
  const alert = page.locator(".workflow-palette").getByRole("button", { name: /^Alert/ })
  await expect(alert).toBeVisible()
  await group.click()
  await expect(group).toHaveAttribute("aria-expanded", "false")
  await expect(alert).toHaveCount(0)
  await page.reload()
  await expect(group).toHaveAttribute("aria-expanded", "false")
  // A search looks inside closed groups.
  await page.getByRole("textbox", { name: "Search nodes" }).fill("alert")
  await expect(alert).toBeVisible()
  await page.getByRole("textbox", { name: "Search nodes" }).fill("")
  await expect(alert).toHaveCount(0)

  const space = () => page.locator(".workflow-workspace").evaluate((element) => ({
    under: document.documentElement.clientHeight - element.getBoundingClientRect().bottom,
    scroll: document.documentElement.scrollHeight - document.documentElement.clientHeight,
  }))
  for (const height of [1200, 860]) {
    await page.setViewportSize({ width: 1440, height })
    await expect.poll(async () => { const { under, scroll } = await space(); return `${under >= 0 && under <= 32} ${scroll <= 0} (${under}, ${scroll})` }).toMatch(/^true true/)
  }
  await axe(page)
  expect(state.errors).toEqual([])
})

test("a node's settings read in words and lead to the nodes around it", async ({ page }) => {
  const state = await setup(page)
  await page.setViewportSize({ width: 1440, height: 1000 })
  await page.goto(`${base}/${flow}`)
  const panel = page.getByRole("complementary", { name: "Note", exact: true })
  await page.locator('.react-flow__node[data-id="note"]').click()
  await expect(panel.getByRole("textbox", { name: "Event name" })).toBeVisible()
  await panel.getByRole("spinbutton", { name: "At most once every" }).fill("5400")
  await expect(panel.getByText("1 h 30 min")).toBeVisible()
  // The schedule that feeds it is one press away.
  await panel.getByRole("button", { name: "Open When" }).click()
  await expect(page.getByRole("complementary", { name: "When", exact: true }).getByRole("button", { name: "Open Tell" })).toBeVisible()

  await page.locator(".workflow-palette").getByRole("button", { name: /^Compare/ }).click()
  const compare = page.getByRole("complementary", { name: "Compare", exact: true })
  await expect(compare.getByText("Greater than", { exact: true })).toBeVisible()
  await compare.getByRole("radio", { name: "Less than", exact: true }).click()
  await expect(compare.getByRole("radio", { name: "Less than", exact: true })).toBeChecked()
  await expect(compare.getByRole("region", { name: "Connections" })).toContainText("Not connected")
  await axe(page)
  await compare.getByRole("button", { name: "Delete node" }).click()
  await expect(compare).toHaveCount(0)
  await expect(page.locator(".react-flow__node")).toHaveCount(3)
  expect(state.errors).toEqual([])
})
