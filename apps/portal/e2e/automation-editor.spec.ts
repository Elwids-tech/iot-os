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

async function setup(page: Page, { mute = null as Mute, activate = true, refuse = false, running = false } = {}) {
  const person = { id: 1, name: "Operator", email: "operator@example.test", impersonation: null as null | object }
  // Who `GET me` answers with, and how: a test signs someone else in or ends the session here.
  const state = { person, session: 200, mute, deploys: [] as { operation_uuid: string; target_state: string }[], sent: [] as unknown[], writes: [] as string[], errors: [] as string[] }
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
    ...(running ? { deployment_generation: 1, deployment_status: "applied", desired_deployment_uuid: "d1", applied_deployment_uuid: "d1", active_revision: 1 } : {}),
  })
  await page.route("**/api/**", async (route) => {
    const request = route.request(), path = new URL(request.url()).pathname
    const json = (body: unknown, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) })
    if (request.method() !== "GET") state.writes.push(`${request.method()} ${path.split("/").pop()}`)
    if (path === "/api/v1/me")
      return state.session === 200
        ? json({ data: { ...state.person, email_verified_at: "2026-01-01", capabilities: { platform_administration: false }, organizations: [context] } })
        : json({ message: state.session === 401 ? "Unauthenticated." : "Server error." }, state.session)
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
    if (path.endsWith("/dag/validate")) return json({ valid: true, diagnostics: [] })
    if (path.endsWith("/deployments") && request.method() === "POST") {
      state.deploys.push(request.postDataJSON())
      return state.deploys.length === 1 ? json({ message: "The runtime did not answer." }, 503) : json({ data: automation() })
    }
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

test("Disable after a failed activation asks to disable, not to activate again", async ({ page }) => {
  const state = await setup(page, { running: true })
  await page.goto(`${base}/${flow}`)
  await page.getByRole("button", { name: "Save and apply" }).click()
  await expect(page.getByText("Deployment response was not confirmed.", { exact: false })).toBeVisible()
  await page.getByRole("button", { name: "Disable", exact: true }).click()
  await expect.poll(() => state.deploys.length).toBe(2)
  expect(state.deploys.map((d) => d.target_state)).toEqual(["active", "inactive"])
  expect(state.deploys[1].operation_uuid).not.toBe(state.deploys[0].operation_uuid)
})

const bo = { id: 2, name: "Bo", email: "bo@example.test", impersonation: null }
const title = (page: Page) => page.getByRole("textbox", { name: "Name", exact: true })
const recovery = (page: Page) => page.getByRole("dialog", { name: "Restore your session" })

/** The editor with an unsaved rename, the clock held so the session read can be made stale. */
async function edited(page: Page) {
  const state = await setup(page)
  await page.clock.install()
  await page.goto(`${base}/${flow}`)
  await title(page).click()
  await title(page).fill("Cold room, renamed")
  return state
}

/** Past the session's cache time, coming back online reads it again. */
async function readSessionAgain(page: Page) {
  await page.clock.fastForward(61_000)
  const read = page.waitForResponse("**/api/v1/me")
  await page.evaluate(() => {
    window.dispatchEvent(new Event("offline"))
    window.dispatchEvent(new Event("online"))
  })
  await read
}

/** Fails on any question the page asks while leaving, and on a password asked of `email`. */
async function watch(page: Page, email: string) {
  const asked: string[] = []
  page.on("dialog", (dialog) => { asked.push(dialog.type()); void dialog.accept() })
  page.on("console", (message) => { if (message.text() === "asked for the other person") asked.push(message.text()) })
  await page.evaluate((email) => {
    new MutationObserver(() => {
      if (document.querySelector('[role="dialog"]')?.textContent?.includes(email)) console.log("asked for the other person")
    }).observe(document.body, { subtree: true, childList: true, characterData: true })
  }, email)
  return asked
}

async function expectTheirOwnWorkspace(page: Page) {
  await expect(page.getByRole("button", { name: /\bBo$/ }).first()).toBeVisible()
  await expect(recovery(page)).toHaveCount(0)
  await expect(page.locator('input[value="Cold room, renamed"]')).toHaveCount(0)
  expect(new URL(page.url()).pathname).not.toContain(flow)
}

test("a session found expired under an edited automation keeps the edit", async ({ page }) => {
  const state = await edited(page)
  await page.route("**/sanctum/csrf-cookie", (route) => route.fulfill({ status: 204 }))
  await page.route("**/api/v1/auth/login", (route) => {
    state.session = 200
    return route.fulfill({ json: { data: { id: 1 } } })
  })
  state.session = 401
  await readSessionAgain(page)
  await recovery(page).getByLabel("Session password").fill("correct-horse")
  await recovery(page).getByRole("button", { name: "Restore session" }).click()
  await expect(recovery(page)).toBeHidden()
  await expect(title(page)).toHaveValue("Cold room, renamed")
  expect(state.errors).toEqual([])
})

test("someone else signing in elsewhere gets their own workspace, not the edit left here", async ({ page }) => {
  const state = await edited(page)
  const asked = await watch(page, bo.email)
  state.session = 401
  await readSessionAgain(page)
  await expect(recovery(page)).toBeVisible()
  state.person = bo
  state.session = 200
  await readSessionAgain(page)
  await expectTheirOwnWorkspace(page)
  expect(asked).toEqual([])
})

test("a recovery dialog opened by another request never asks for the next person's password", async ({ page }) => {
  const state = await edited(page)
  const asked = await watch(page, bo.email)
  // Another request found the session gone; the session itself was not read again.
  await page.evaluate(() => window.dispatchEvent(new Event("iot-session-expired")))
  await expect(recovery(page)).toBeVisible()
  // The same person answering keeps the page and the edit.
  await readSessionAgain(page)
  await expect(recovery(page)).toContainText("operator@example.test")
  await expect(page.locator('input[value="Cold room, renamed"]')).toHaveCount(1)
  state.person = bo
  await readSessionAgain(page)
  await expectTheirOwnWorkspace(page)
  expect(asked).toEqual([])
})

test("an impersonation started in another tab reloads; leaving one here returns to where it started", async ({ page, baseURL }) => {
  const state = await edited(page)
  await watch(page, bo.email)
  const operator = state.person
  const impersonation = { impersonator: { id: 1, name: "Operator", email: "operator@example.test" }, started_at: "2026-10-01T00:00:00Z" }
  state.person = { ...bo, impersonation }
  await readSessionAgain(page)
  await expect(page.getByText("You are impersonating Bo")).toBeVisible()
  await expect(page.locator('input[value="Cold room, renamed"]')).toHaveCount(0)

  await page.goto(`${base}/${flow}`)
  await title(page).waitFor()
  await page.route("**/admin-return", (route) => route.fulfill({ contentType: "text/html", body: "<h1>Administration</h1>" }))
  await page.route("**/api/v1/auth/impersonation", async (route) => {
    // The session is the administrator's again before the answer arrives.
    state.person = operator
    await readSessionAgain(page)
    await route.fulfill({ json: { data: { return_url: new URL("/admin-return", baseURL).href } } })
  })
  await page.getByRole("button", { name: "Leave impersonation" }).click()
  await expect(page.getByRole("heading", { name: "Administration" })).toBeVisible()
  await page.waitForTimeout(500)
  expect(new URL(page.url()).pathname).toBe("/admin-return")
})

test("signing out elsewhere leaves no edit behind and asks nothing", async ({ page }) => {
  const state = await edited(page)
  const asked = await watch(page, bo.email)
  await page.route("**/sanctum/csrf-cookie", (route) => route.fulfill({ status: 204 }))
  state.session = 401
  // What another tab of the portal says once it has signed out.
  await page.evaluate(() => new BroadcastChannel("iot-os.session").postMessage("signed-out"))
  await expect(page.getByRole("heading", { name: "Sign in", exact: true })).toBeVisible()
  await expect(page.getByRole("alertdialog")).toHaveCount(0)
  await expect(page.getByRole("dialog")).toHaveCount(0)
  await expect(page.locator('input[value="Cold room, renamed"]')).toHaveCount(0)
  expect(asked).toEqual([])
  expect(state.errors).toEqual([])
})

test("a session read that fails leaves the loaded workspace and its edit", async ({ page }) => {
  const state = await edited(page)
  for (const status of [500, 503, 429]) {
    state.session = status
    await readSessionAgain(page)
    await expect(title(page)).toHaveValue("Cold room, renamed")
    await expect(page.getByRole("button", { name: "Retry connection" })).toHaveCount(0)
  }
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

/** Holds the answer to one write until the returned function is called. */
async function held(page: Page, url: string, method: string) {
  let release = () => {}
  const gate = new Promise<void>((resolve) => { release = resolve })
  await page.route(url, async (route) => {
    if (route.request().method() === method) await gate
    return route.fallback()
  })
  return release
}

test("an edit made while a save is on its way is kept and still unsaved", async ({ page }) => {
  const state = await setup(page)
  await page.route(`**/workflows/${flow}`, (route) => {
    if (route.request().method() !== "PUT") return route.fallback()
    const sent = route.request().postDataJSON() as { name: string; workflow: object }
    return route.fulfill({ json: { data: { uuid: flow, name: sent.name, workflow: sent.workflow, draft_revision: 3, definition_hash: "b", layout: null, layout_revision: 0, deployment_generation: 0, deployment_status: "draft" } } })
  })
  const release = await held(page, `**/workflows/${flow}`, "PUT")
  await page.goto(`${base}/${flow}`)
  const nodes = page.locator(".react-flow__node")
  await expect(nodes).toHaveCount(3)
  await title(page).click()
  await title(page).fill("Cold room, renamed")
  await page.locator('[data-guide="automation.save"]').click()
  // Removed while the save is on its way.
  await page.locator('.react-flow__node[data-id="note"]').click()
  await page.keyboard.press("Delete")
  await expect(nodes).toHaveCount(2)
  const saved = page.waitForResponse((response) => response.request().method() === "PUT")
  release()
  await saved
  await expect(page.locator('[data-guide="automation.save"]')).toBeEnabled()
  await expect(nodes).toHaveCount(2)
  expect(state.errors).toEqual([])
})

test("the first save moves to the automation's own address and keeps the page", async ({ page }) => {
  const state = await setup(page)
  const made = "28b842d4-dbe9-44b7-a82f-8409bf314a02"
  let saved: object | undefined
  await page.route("**/workflows", (route) => {
    if (route.request().method() !== "POST") return route.fallback()
    const sent = route.request().postDataJSON() as { name: string; workflow: object }
    saved = { uuid: made, name: sent.name, workflow: sent.workflow, draft_revision: 1, definition_hash: "a", layout: null, layout_revision: 0, deployment_generation: 0, deployment_status: "draft" }
    return route.fulfill({ status: 201, json: { data: saved } })
  })
  await page.route(`**/workflows/${made}`, (route) => route.fulfill({ json: { data: saved } }))
  const release = await held(page, "**/workflows", "POST")
  await page.goto(`${base}/new`)
  await title(page).click()
  await title(page).fill("Night setback")
  await page.locator('[data-guide="automation.save"]').click()
  // Typed while the save is on its way: it stays, and nothing asks about leaving.
  await title(page).click()
  await title(page).fill("Night setback, weekdays")
  release()
  await expect(page).toHaveURL(`${base}/${made}`)
  await expect(title(page)).toHaveValue("Night setback, weekdays")
  await expect(page.getByRole("alertdialog")).toHaveCount(0)
  // A reload opens the saved automation, not another empty one.
  page.on("dialog", (dialog) => void dialog.accept())
  await page.reload()
  await expect(title(page)).toHaveValue("Night setback")
  expect(state.errors).toEqual([])
})

/** Answers the first save of a new automation; `server` is the workflow as the API holds it. */
async function firstSave(page: Page) {
  const made = "28b842d4-dbe9-44b7-a82f-8409bf314a03"
  let answered = () => {}
  const api = {
    made,
    server: undefined as object | undefined,
    /** Resolves once the workflow has been read at its own address. */
    read: new Promise<void>((resolve) => { answered = resolve }),
  }
  await page.route("**/workflows", (route) => {
    if (route.request().method() !== "POST") return route.fallback()
    const sent = route.request().postDataJSON() as { name: string; workflow: object }
    api.server = { uuid: made, name: sent.name, workflow: sent.workflow, draft_revision: 1, definition_hash: "a", layout: null, layout_revision: 0, deployment_generation: 0, deployment_status: "draft" }
    return route.fulfill({ status: 201, json: { data: api.server } })
  })
  await page.route(`**/workflows/${made}`, async (route) => {
    await route.fulfill({ json: { data: api.server } })
    answered()
  })
  return api
}

test("the first save of a placed node shows no conflict with itself", async ({ page }) => {
  const state = await setup(page)
  const api = await firstSave(page)
  await page.route(`**/workflows/${api.made}/layout`, async (route) => {
    // The workflow is read between the two writes, before its layout is stored.
    await api.read
    api.server = { ...api.server, layout: route.request().postDataJSON().layout, layout_revision: 1 }
    await route.fulfill({ json: { data: api.server } })
  })
  await page.goto(`${base}/new`)
  await page.locator(".workflow-palette").getByRole("button", { name: /^Schedule/ }).click()
  await expect(page.locator(".react-flow__node")).toHaveCount(1)
  const stored = page.waitForResponse(`**/workflows/${api.made}/layout`)
  await page.locator('[data-guide="automation.save"]').click()
  await stored
  await expect(page.locator('[data-guide="automation.save"]')).toBeEnabled()
  await page.waitForTimeout(1000)
  await expect(page.getByText("A newer revision was saved elsewhere")).toHaveCount(0, { timeout: 1 })
  expect(state.errors).toEqual([])
})

test("a first save with nothing to arrange keeps the same editor", async ({ page }) => {
  const state = await setup(page)
  const api = await firstSave(page)
  await page.goto(`${base}/new`)
  await title(page).click()
  await title(page).fill("Night setback")
  await title(page).evaluate((element) => element.setAttribute("data-mark", "kept"))
  await page.locator('[data-guide="automation.save"]').click()
  await expect(page).toHaveURL(`${base}/${api.made}`)
  await page.waitForTimeout(1000)
  await expect(title(page)).toHaveAttribute("data-mark", "kept")
  expect(state.errors).toEqual([])
})

test("a first read answered after the save finished is not taken for someone else's change", async ({ page }) => {
  const state = await setup(page)
  const api = await firstSave(page)
  let asked = () => {}
  let written = () => {}
  const reading = new Promise<void>((resolve) => { asked = resolve })
  const layout = new Promise<void>((resolve) => { written = resolve })
  let reads = 0
  await page.route(`**/workflows/${api.made}`, async (route) => {
    // The first read finds the workflow without its layout, and its answer is slow.
    const found = api.server
    if (++reads === 1) {
      asked()
      await layout
      await new Promise((resolve) => setTimeout(resolve, 500))
    }
    await route.fulfill({ json: { data: found } }).catch(() => {})
  })
  await page.route(`**/workflows/${api.made}/layout`, async (route) => {
    await reading
    api.server = { ...api.server, layout: route.request().postDataJSON().layout, layout_revision: 1 }
    await route.fulfill({ json: { data: api.server } })
    written()
  })
  await page.goto(`${base}/new`)
  await page.locator(".workflow-palette").getByRole("button", { name: /^Schedule/ }).click()
  await page.locator('[data-guide="automation.save"]').click()
  await expect.poll(() => reads).toBe(2)
  await expect(page.locator('[data-guide="automation.save"]')).toBeEnabled()
  await page.waitForTimeout(1000)
  await expect(page.getByText("A newer revision was saved elsewhere")).toHaveCount(0, { timeout: 1 })
  expect(state.errors).toEqual([])
})

test("test scenarios say why they could not be loaded or saved", async ({ page }) => {
  await setup(page)
  await page.route(`**/workflows/${flow}/scenarios`, (route) =>
    route.request().method() === "POST"
      ? route.fulfill({ status: 422, json: { message: "Name the scenario.", errors: { name: ["Name the scenario."] } } })
      : route.fulfill({ status: 503, json: { message: "Scenarios are not available now." } }),
  )
  await page.goto(`${base}/${flow}`)
  await page.getByRole("tab", { name: "Simulation" }).click()
  await expect(page.getByText("Scenarios are not available now.", { exact: true })).toBeVisible()

  await page.getByRole("button", { name: "New scenario" }).click()
  await page.getByRole("textbox", { name: "Scenario name" }).fill("")
  await page.getByRole("button", { name: "Save scenario" }).click()
  await expect(page.getByText("Name the scenario.", { exact: true })).toBeVisible()
  await expect(page.getByText("The API request failed.")).toHaveCount(0)
})

test("Stop all actions refused for a newer setting says so in its dialog, and works when pressed again", async ({ page }) => {
  const state = await setup(page)
  const settings = { enabled: true, stopped: false, revision: 1 }
  const sent: number[] = []
  await page.route("**/dag/settings", (route) => {
    if (route.request().method() !== "PUT") return route.fulfill({ json: { data: settings } })
    const body = route.request().postDataJSON() as typeof settings
    sent.push(body.revision)
    if (body.revision !== settings.revision) return route.fulfill({ status: 409, json: { message: "Settings changed." } })
    Object.assign(settings, body, { revision: settings.revision + 1 })
    return route.fulfill({ json: { data: settings } })
  })
  await page.goto(base)
  await page.getByRole("button", { name: "Automation settings" }).click()
  await page.getByRole("menuitem", { name: "Stop all automation actions…" }).click()
  const dialog = page.getByRole("alertdialog", { name: "Stop all automation actions?" })
  // Someone else saves a setting while the dialog is open.
  settings.revision = 2
  await dialog.getByRole("button", { name: "Stop all actions" }).click()
  await expect(dialog.getByRole("alert")).toContainText("Someone else changed these settings a moment ago")
  await dialog.getByRole("button", { name: "Stop all actions" }).click()
  await expect(dialog).toHaveCount(0)
  await expect(page.getByText("Automation actions are stopped", { exact: true })).toBeVisible()
  expect(sent).toEqual([1, 2])
  expect(state.errors).toEqual([])
})

test("stopping or resuming again after the answer was lost finds it done, and blames nobody", async ({ page }) => {
  const state = await setup(page)
  const settings = { enabled: true, stopped: false, revision: 1 }
  const answers: string[] = []
  await page.route("**/dag/settings", (route) => {
    if (route.request().method() !== "PUT") return route.fulfill({ json: { data: settings } })
    const body = route.request().postDataJSON() as typeof settings
    if (body.revision !== settings.revision) {
      answers.push("refused")
      return route.fulfill({ status: 409, json: { message: "Settings changed." } })
    }
    // Stored, but the answer never arrives.
    answers.push("lost")
    Object.assign(settings, body, { revision: settings.revision + 1 })
    return route.abort()
  })
  await page.goto(base)
  await page.getByRole("button", { name: "Automation settings" }).click()
  await page.getByRole("menuitem", { name: "Stop all automation actions…" }).click()
  const dialog = page.getByRole("alertdialog", { name: "Stop all automation actions?" })
  await dialog.getByRole("button", { name: "Stop all actions" }).click()
  await expect(dialog.getByRole("alert")).toContainText("The connection dropped")
  await dialog.getByRole("button", { name: "Stop all actions" }).click()
  await expect(dialog).toHaveCount(0)
  const stopped = page.getByText("Automation actions are stopped", { exact: true })
  await expect(stopped).toBeVisible()

  const resume = page.getByRole("button", { name: "Resume", exact: true })
  await resume.click()
  await expect(page.getByText(/The connection dropped/)).toBeVisible()
  await resume.click()
  await expect(stopped).toHaveCount(0)
  await expect(page.getByText(/Someone else changed|The connection dropped/)).toHaveCount(0)
  expect(answers).toEqual(["lost", "refused", "lost", "refused"])
  expect(state.errors).toEqual([])
})
