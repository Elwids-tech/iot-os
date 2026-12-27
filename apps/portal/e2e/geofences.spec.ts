import AxeBuilder from "@axe-core/playwright"
import { test, expect, type Page } from "@playwright/test"

/** The geofence editor (spec 005) against a mocked API: saving over a newer revision, and the map view. */
const org = "08b842d4-dbe9-44b7-a82f-8409bf31401a"
const fenceId = "31111111-1111-4111-8111-111111111111"
const deviceId = "21111111-1111-4111-8111-111111111111"
const path = `/organizations/${org}/geofences`
const policy = { outside_for_seconds: 60, max_gap_seconds: 45, minimum_samples: 2, uncertainty_metres: 2 }
const stamp = "2026-10-01T00:00:00Z"

async function setup(page: Page, devices: Record<string, boolean> = { view: true, manage: true, activate: true }) {
  const fence = {
    uuid: fenceId, name: "Yard", revision: 1, created_at: stamp, updated_at: stamp,
    geometry: { type: "Polygon", coordinates: [[[-114.001, 50.999], [-113.999, 50.999], [-113.999, 51.001], [-114.001, 50.999]]] },
    assignments: [{ uuid: "a1", status: "active", target: "active", policy, device: { uuid: deviceId, name: "Tracker" } }],
  }
  const made = "32222222-2222-4222-8222-222222222222"
  type Sent = { operation_uuid: string; expected_revision: number; name: string; assignments: { device_uuid: string; policy: typeof policy }[] }
  /** `made` is each new fence the API stored, with the request that made it; `versions` every name it stored. */
  const state = {
    fence, created: undefined as typeof fence | undefined, made: [] as Sent[], versions: [] as string[], refuseRemovals: false,
    posts: [] as Sent[], puts: [] as Sent[], errors: [] as string[], activation: undefined as unknown,
    /** The changes the API stored, by their ID, each with the activation it made. */
    changes: new Map<string, unknown>(),
    create(body: Sent) {
      state.made.push(body)
      state.versions.push(body.name)
      state.created = { ...fence, uuid: made, name: body.name }
    },
    /** As the API: a device left out stays on the fence until the runtime has turned its rule off, or has refused to. */
    change(of: typeof fence, body: Sent) {
      state.versions.push(body.name)
      const kept = (device: string) => body.assignments.find((assignment) => assignment.device_uuid === device)
      const left = state.refuseRemovals ? "failed" : "removing"
      const added = body.assignments.filter((one) => !of.assignments.some((assignment) => assignment.device.uuid === one.device_uuid))
      const next = {
        ...of, name: body.name, revision: of.revision + 1,
        assignments: [
          ...of.assignments.map((assignment) => ({ ...assignment, status: kept(assignment.device.uuid) ? "pending" : left, target: kept(assignment.device.uuid) ? "active" : "inactive", policy: kept(assignment.device.uuid)?.policy ?? assignment.policy })),
          ...added.map((one, index) => ({ uuid: `n${index}`, status: "pending", target: "active", policy: one.policy, device: { uuid: one.device_uuid, name: "Added" } })),
        ],
      }
      state.activation = {
        uuid: "b1", geofence_revision: next.revision, status: state.refuseRemovals ? "partial_failure" : "succeeded", created_at: stamp, updated_at: stamp,
        items: next.assignments.map((assignment, index) => ({
          id: index + 1, assignment_uuid: assignment.uuid, device_uuid: assignment.device.uuid, operation_uuid: `o${index}`,
          target: kept(assignment.device.uuid) ? "active" : "inactive", status: assignment.status === "failed" ? "failed" : "succeeded",
          diagnostic: assignment.status === "failed" ? "Wait for the pending deployment." : null,
        })),
      }
      state.changes.set(body.operation_uuid, state.activation)
      return next
    },
  }
  page.on("pageerror", (error) => state.errors.push(error.message))
  const organization = { uuid: org, name: "Acme", slug: "acme", capabilities: { devices } }
  // No tiles: the map only needs to hold a view.
  await page.route("https://tile.openstreetmap.org/**", (route) => route.abort())
  await page.route("**/api/**", async (route) => {
    const request = route.request(), url = new URL(request.url()).pathname
    const json = (data: unknown, status = 200) => route.fulfill({ status, json: data })
    if (url === "/api/v1/me")
      return json({ data: { id: 1, name: "Operator", email: "operator@example.test", email_verified_at: stamp, capabilities: { platform_administration: false }, organizations: [organization] } })
    if (url.endsWith("/context")) return json({ data: organization })
    if (url.endsWith("/location-bindings")) return json({ data: [{ device_uuid: deviceId, device_name: "Tracker" }] })
    if (url.endsWith("/geofences") && request.method() === "POST") {
      const body = request.postDataJSON()
      state.posts.push(body)
      // As the API: an ID it knows is answered with the fence it made, or refused when it made it of something else.
      const known = state.made.find((one) => one.operation_uuid === body.operation_uuid)
      if (known && JSON.stringify(known) !== JSON.stringify(body)) return json({ message: "The operation UUID was already used for a different geofence activation." }, 409)
      if (!known) state.create(body)
      return json({ data: state.created, activation: { uuid: "b1", geofence_revision: 1, status: "succeeded", items: [], created_at: stamp, updated_at: stamp } })
    }
    if (url.endsWith(`/geofences/${made}`) && request.method() === "PUT") {
      const body = request.postDataJSON()
      const known = state.changes.get(body.operation_uuid)
      state.puts.push(body)
      if (known) return json({ data: state.created, activation: known })
      if (body.expected_revision !== state.created!.revision) return json({ message: "The geofence changed. Reload before saving." }, 409)
      state.created = state.change(state.created!, body)
      return json({ data: state.created, activation: state.activation })
    }
    if (url.endsWith(`/geofences/${made}`)) return json({ data: state.created })
    if (url.endsWith(`/geofences/${fenceId}`) && request.method() === "PUT") {
      const body = request.postDataJSON()
      // As the API: an ID it knows is answered with what was made, and nothing more is.
      const known = state.changes.get(body.operation_uuid)
      state.puts.push(body)
      if (known) return json({ data: state.fence, activation: known })
      if (body.expected_revision !== state.fence.revision) return json({ message: "The geofence changed. Reload before saving." }, 409)
      state.fence = state.change(state.fence, body)
      return json({ data: state.fence, activation: state.activation })
    }
    if (url.endsWith(`/geofences/${fenceId}`)) return json({ data: state.fence })
    if (url.endsWith("/geofences")) return json({ data: [state.fence], meta: { current_page: 1, last_page: 1, total: 1 } })
    if (url.includes("/activations/")) return json({ data: state.activation ?? { uuid: "b1", geofence_revision: state.fence.revision, status: "succeeded", items: [], created_at: stamp, updated_at: stamp } })
    return json({ data: [], meta: { current_page: 1, last_page: 1, total: 0 } })
  })
  return state
}

const name = (page: Page) => page.getByLabel("Name", { exact: true })
const save = (page: Page) => page.getByRole("button", { name: "Save and activate" })

test("a fence reopened after someone else saved shows their version before it can be saved over", async ({ page }) => {
  const state = await setup(page)
  await page.clock.install()
  await page.goto(`${path}/${fenceId}`)
  await expect(name(page)).toHaveValue("Yard")
  await page.getByRole("link", { name: "Geofences" }).first().click()
  state.fence = { ...state.fence, name: "Yard, widened", revision: 2 }
  // The cached copy is stale by now: it is shown, then read again.
  await page.clock.fastForward(20_000)
  await page.getByRole("link", { name: "Yard" }).click()
  await expect(name(page)).toHaveValue("Yard, widened")
  await save(page).click()
  await expect.poll(() => state.puts.length).toBe(1)
  expect(state.puts[0].expected_revision).toBe(2)
  await expect(page.getByText("This geofence was changed since you opened it")).toHaveCount(0)
  expect(state.errors).toEqual([])
})

test("unsaved edits are not saved over a newer revision, and can be reloaded", async ({ page }) => {
  const state = await setup(page)
  await page.goto(`${path}/${fenceId}`)
  await name(page).fill("My yard")
  state.fence = { ...state.fence, name: "Their yard", revision: 2 }
  await save(page).click()
  await expect(page.getByText("This geofence was changed since you opened it")).toBeVisible()
  await expect(name(page)).toHaveValue("My yard")
  expect(state.puts.map((put) => put.expected_revision)).toEqual([1])
  await page.getByRole("button", { name: "Reload", exact: true }).click()
  await expect(name(page)).toHaveValue("Their yard")
  await expect(page.getByText("This geofence was changed since you opened it")).toHaveCount(0)
  await expect(page.getByText("The geofence changed. Reload before saving.")).toHaveCount(0)
  expect(state.errors).toEqual([])
})

test("a fence is on the map before the map's own pictures are", async ({ page }) => {
  const state = await setup(page)
  // A map server that is slow, or never answers.
  await page.route("https://tile.openstreetmap.org/**", () => {})
  await page.goto(`${path}/${fenceId}`)
  await expect(page.getByRole("button", { name: "Geofence point 1" })).toBeVisible()
  await page.getByRole("button", { name: "Add point" }).click()
  await expect(page.getByRole("button", { name: "Geofence point 4" })).toBeVisible()
  expect(state.errors).toEqual([])
})

test("a map made anew, when the person may no longer change the fence, shows the fence", async ({ page }) => {
  const may: Record<string, boolean> = { view: true, manage: true, activate: true }
  const state = await setup(page, may)
  await page.goto(`${path}/${fenceId}`)
  await expect(page.getByRole("button", { name: "Geofence point 1" })).toBeVisible()
  may.manage = false
  // What the person may do is asked again when the connection comes back, once the last answer is old.
  await page.clock.setFixedTime(Date.now() + 60_000)
  await page.context().setOffline(true)
  await page.context().setOffline(false)
  await expect(page.getByLabel("GPS location map")).toBeVisible()
  await expect(page.getByRole("button", { name: "Geofence point 1" })).toHaveCount(0)
  expect(state.errors).toEqual([])
})

test("typing and adding a point leave the map where the person put it", async ({ page }) => {
  const state = await setup(page)
  await page.goto(`${path}/${fenceId}`)
  const point = page.getByRole("button", { name: "Geofence point 1" })
  await expect(point).toBeVisible()
  const map = page.locator(".maplibregl-canvas")
  const fitted = (await point.boundingBox())!
  // Pan from an empty part of the map.
  const box = (await map.boundingBox())!
  await page.mouse.move(box.x + 60, box.y + 60)
  await page.mouse.down()
  await page.mouse.move(box.x + 160, box.y + 120, { steps: 8 })
  await page.mouse.up()
  await expect.poll(async () => (await point.boundingBox())!.x).toBeGreaterThan(fitted.x + 50)
  // Let the drag's glide end before reading where the point rests.
  await page.waitForTimeout(1500)
  const panned = (await point.boundingBox())!
  await name(page).fill("Yard east")
  await page.getByRole("button", { name: "Add point" }).click()
  await expect(page.getByRole("button", { name: "Geofence point 4" })).toBeVisible()
  const after = (await point.boundingBox())!
  expect(Math.abs(after.x - panned.x)).toBeLessThan(2)
  expect(Math.abs(after.y - panned.y)).toBeLessThan(2)
  expect(state.errors).toEqual([])
})

test("leaving with unsaved edits asks first", async ({ page }) => {
  const state = await setup(page)
  await page.goto(`${path}/${fenceId}`)
  await name(page).fill("My yard")
  await page.getByRole("link", { name: "Geofences" }).first().click()
  const ask = page.getByRole("alertdialog", { name: "Leave without saving?" })
  await ask.getByRole("button", { name: "Keep editing" }).click()
  await expect(name(page)).toHaveValue("My yard")
  // Saved, there is nothing to ask about.
  await save(page).click()
  await expect.poll(() => state.puts.length).toBe(1)
  await page.getByRole("link", { name: "Geofences" }).first().click()
  await expect(page).toHaveURL(path)
  expect(state.errors).toEqual([])
})

/** Opens a new fence from the list, draws it, and fills it in as Dock with one device. */
async function drawDock(page: Page) {
  await page.goto(path)
  await page.getByRole("link", { name: "New geofence" }).click()
  const map = page.locator(".maplibregl-canvas")
  await expect(map).toBeVisible()
  // The map takes clicks once its style has loaded.
  await page.waitForTimeout(1000)
  for (const position of [{ x: 100, y: 100 }, { x: 260, y: 110 }, { x: 180, y: 240 }]) await map.click({ button: "right", position })
  await expect(page.getByText("3 points · ring closes automatically when saved.")).toBeVisible()
  await name(page).fill("Dock")
  await page.getByRole("combobox", { name: /Assigned GPS devices/ }).click()
  await page.getByRole("option", { name: "Tracker" }).click()
  await page.keyboard.press("Escape")
}

test("a new fence is saved without a question, and Back gives an empty form", async ({ page }) => {
  const state = await setup(page)
  await drawDock(page)
  await save(page).click()
  await expect(page).toHaveURL(/32222222-2222-4222-8222-222222222222\?activation=b1$/)
  await expect(page.getByRole("alertdialog")).toHaveCount(0)
  // The saved fence's own page is up: the new-fence form shows the same name until then.
  await expect(page.getByText("Event history")).toBeVisible()
  await expect(name(page)).toHaveValue("Dock")
  await page.goBack()
  await expect(page).toHaveURL(`${path}/new`)
  await expect(name(page)).toHaveValue("")
  await expect(page.getByText("Add at least three points.")).toBeVisible()
  expect(state.errors).toEqual([])
})

/** The connection drops before the answer of the next save arrives: the API stored it, or never got it. */
async function loseAnswer(page: Page, method: "POST" | "PUT", state: Awaited<ReturnType<typeof setup>>, arrived = true) {
  let lost = false
  await page.route(method === "POST" ? "**/geofences" : "**/geofences/*", async (route) => {
    if (lost || route.request().method() !== method) return route.fallback()
    lost = true
    const body = route.request().postDataJSON()
    if (method === "POST") {
      state.posts.push(body)
      if (arrived && !state.made.some((one) => one.operation_uuid === body.operation_uuid)) state.create(body)
    } else {
      state.puts.push(body)
      if (arrived && state.created) state.created = state.change(state.created, body)
      else if (arrived) state.fence = state.change(state.fence, body)
    }
    await route.abort("connectionreset")
  })
}
const dropped = (page: Page) => page.getByText("The connection dropped before the server answered.")

test("a new fence saved again after a lost answer is the same request, not a second fence", async ({ page }) => {
  const state = await setup(page)
  await drawDock(page)
  await loseAnswer(page, "POST", state)
  await save(page).click()
  await expect(page.getByText("The connection dropped before the server answered.")).toBeVisible()
  await expect(name(page)).toHaveValue("Dock")
  await save(page).click()
  await expect(page).toHaveURL(/\/geofences\/32222222-2222-4222-8222-222222222222\?activation=b1$/)
  expect(state.posts).toHaveLength(2)
  // The API answers a repeated ID with the activation it already made.
  expect(state.posts[1]).toEqual(state.posts[0])
  expect(state.made).toHaveLength(1)
  expect(state.errors).toEqual([])
})

for (const [what, arrived, versions] of [
  ["was stored", true, ["Dock", "Dock east"]],
  // Never made as it was first: nothing of the old version is turned on.
  ["never arrived", false, ["Dock east"]],
] as const) {
  test(`a new fence renamed after a lost answer is one fence with the new name, when the first request ${what}`, async ({ page }) => {
    const state = await setup(page)
    await drawDock(page)
    await loseAnswer(page, "POST", state, arrived)
    await save(page).click()
    await expect(dropped(page)).toBeVisible()
    await name(page).fill("Dock east")
    await save(page).click()
    await expect(page).toHaveURL(/\/geofences\/32222222-2222-4222-8222-222222222222\?activation=b1$/)
    await expect(page.getByText("Event history")).toBeVisible()
    await expect(name(page)).toHaveValue("Dock east")
    await expect(page.getByText("Unsaved changes")).toHaveCount(0)
    expect(state.made).toHaveLength(1)
    expect(state.created?.name).toBe("Dock east")
    expect(state.versions).toEqual(versions)
    expect(state.errors).toEqual([])
  })
}

test("a new fence edited after each of several lost answers is still one fence, with the last edit", async ({ page }) => {
  const state = await setup(page)
  await drawDock(page)
  // The first never arrives, the second makes the fence, and neither is answered.
  for (const [arrived, next] of [[false, "Dock east"], [true, "Dock west"]] as const) {
    await loseAnswer(page, "POST", state, arrived)
    await save(page).click()
    await expect(dropped(page)).toBeVisible()
    await name(page).fill(next)
  }
  // Found, but the change to it is not answered either: the form goes on as that fence.
  await loseAnswer(page, "PUT", state)
  await save(page).click()
  await expect(page).toHaveURL(/\/geofences\/32222222-2222-4222-8222-222222222222\?activation=b1$/)
  await expect(dropped(page)).toBeVisible()
  await expect(name(page)).toHaveValue("Dock west")
  await expect(page.getByText("Unsaved changes")).toBeVisible()
  await expect(page.getByRole("alertdialog")).toHaveCount(0)
  await save(page).click()
  await expect(page.getByText("Unsaved changes")).toHaveCount(0)
  await expect(page.getByText("Revision 2", { exact: true })).toBeVisible()
  expect(state.made.map((made) => made.name)).toEqual(["Dock east"])
  expect(state.versions).toEqual(["Dock east", "Dock west"])
  expect(state.puts).toHaveLength(2)
  expect(state.puts[1]).toEqual(state.puts[0])
  expect(state.errors).toEqual([])
})

test("a changed fence saved again after a lost answer is saved, not refused as someone else's change", async ({ page }) => {
  const state = await setup(page)
  await page.goto(`${path}/${fenceId}`)
  await name(page).fill("Yard east")
  await loseAnswer(page, "PUT", state)
  await save(page).click()
  await expect(page.getByText("The connection dropped before the server answered.")).toBeVisible()
  await save(page).click()
  await expect(page).toHaveURL(/activation=b1$/)
  expect(state.puts).toHaveLength(2)
  expect(state.puts[1]).toEqual(state.puts[0])
  await expect(page.getByText("Unsaved changes")).toHaveCount(0)
  await expect(page.getByText("This geofence was changed since you opened it")).toHaveCount(0)
  expect(state.errors).toEqual([])
})

const changedNotice = (page: Page) => page.getByText("This geofence was changed since you opened it")
for (const arrived of [true, false]) {
  test(`a fence edited again after a lost answer is saved with the last edit, when the first ${arrived ? "was stored" : "never arrived"}`, async ({ page }) => {
    const state = await setup(page)
    await page.goto(`${path}/${fenceId}`)
    await name(page).fill("Yard east")
    await loseAnswer(page, "PUT", state, arrived)
    await save(page).click()
    await expect(dropped(page)).toBeVisible()
    await name(page).fill("Yard west")
    // The newer version is the form's own, and nobody is told that it is someone else's.
    await expect(changedNotice(page)).toHaveCount(0)
    await save(page).click()
    await expect(page).toHaveURL(/activation=b1$/)
    await expect(name(page)).toHaveValue("Yard west")
    await expect(page.getByText("Unsaved changes")).toHaveCount(0)
    expect(state.fence.name).toBe("Yard west")
    // An ID is never sent with other content: the API would refuse it.
    expect(state.versions).toEqual(arrived ? ["Yard east", "Yard west"] : ["Yard west"])
    expect(state.errors).toEqual([])
  })
}

test("an edit that never arrived does not come back with the next one", async ({ page }) => {
  const state = await setup(page)
  await page.goto(`${path}/${fenceId}`)
  await loseAnswer(page, "PUT", state)
  // Over the version whose answer was lost, once the page has found it.
  let cut = 0
  await page.route("**/geofences/*", (route) => {
    if (cut || route.request().method() !== "PUT" || route.request().postDataJSON().expected_revision !== 2) return route.fallback()
    cut++
    return route.abort("connectionreset")
  })
  for (const [edit, lost] of [["Yard east", 0], ["Yard west", 1]] as const) {
    await name(page).fill(edit)
    await save(page).click()
    await expect.poll(() => cut).toBe(lost)
    await expect(dropped(page)).toBeVisible()
  }
  await name(page).fill("Yard south")
  await save(page).click()
  await expect(page).toHaveURL(/activation=b1$/)
  expect(state.versions).toEqual(["Yard east", "Yard south"])
  expect(state.errors).toEqual([])
})

test("an edit after a lost answer never overwrites what someone else saved since", async ({ page }) => {
  const state = await setup(page)
  await page.goto(`${path}/${fenceId}`)
  await name(page).fill("Yard east")
  await loseAnswer(page, "PUT", state)
  await save(page).click()
  await expect(dropped(page)).toBeVisible()
  state.fence = { ...state.fence, name: "Named by a colleague", revision: 3 }
  await name(page).fill("Yard west")
  await save(page).click()
  await expect(changedNotice(page)).toBeVisible()
  await expect(name(page)).toHaveValue("Yard west")
  expect(state.fence.name).toBe("Named by a colleague")
  expect(state.versions).toEqual(["Yard east"])
  await page.getByRole("button", { name: "Reload" }).click()
  await expect(name(page)).toHaveValue("Named by a colleague")
  expect(state.errors).toEqual([])
})

const spareId = "22222222-1111-4111-8111-111111111111"
const spareRule = { outside_for_seconds: 600, max_gap_seconds: 300, minimum_samples: 5, uncertainty_metres: 12.5 }

/** Two devices, each with a rule of its own, as the integration API can save them. */
function ownRules(state: Awaited<ReturnType<typeof setup>>) {
  state.fence.assignments = [
    state.fence.assignments[0],
    { uuid: "a2", status: "active", target: "active", policy: spareRule, device: { uuid: spareId, name: "Spare" } },
  ]
}
const rulesSent = (put: { assignments: { device_uuid: string; policy: typeof policy }[] }) => put.assignments.map((assignment) => [assignment.device_uuid, assignment.policy])

test("renaming a fence whose devices have rules of their own keeps each rule", async ({ page }) => {
  const state = await setup(page)
  ownRules(state)
  await page.route("**/location-bindings", (route) => route.fulfill({ json: { data: [
    { device_uuid: deviceId, device_name: "Tracker" }, { device_uuid: spareId, device_name: "Spare" }, { device_uuid: "23333333-1111-4111-8111-111111111111", device_name: "New one" },
  ] } }))
  await page.goto(`${path}/${fenceId}`)
  await name(page).fill("Yard east")
  await save(page).click()
  await expect.poll(() => state.puts.length).toBe(1)
  expect(rulesSent(state.puts[0])).toEqual([[deviceId, policy], [spareId, spareRule]])

  const rules = page.getByRole("list", { name: "Rules by device" })
  await expect(rules.getByRole("listitem").filter({ hasText: "Tracker" })).toContainText("60 s")
  await expect(rules.getByRole("listitem").filter({ hasText: "Spare" })).toContainText("600 s")
  await expect(page.getByLabel("Outside duration")).toHaveCount(0)
  await expect(page.getByText("Unsaved changes")).toHaveCount(0)
  await accessible(page)

  // A device added here says which rule it gets before it is saved.
  await page.getByRole("combobox", { name: /Assigned GPS devices/ }).click()
  await page.getByRole("option", { name: "New one" }).click()
  await page.keyboard.press("Escape")
  await expect(rules.getByRole("listitem").filter({ hasText: "New one" })).toContainText("60 s")
  expect(state.errors).toEqual([])
})

test("a fence whose devices have rules of their own gets one rule only when someone asks for it", async ({ page }) => {
  const state = await setup(page)
  ownRules(state)
  await page.goto(`${path}/${fenceId}`)
  await page.getByRole("button", { name: "Use one rule for all" }).click()
  await expect(page.getByRole("list", { name: "Rules by device" })).toHaveCount(0)
  await expect(page.getByText("Unsaved changes")).toBeVisible()
  await page.getByLabel("Outside duration").fill("90")
  await save(page).click()
  await expect.poll(() => state.puts.length).toBe(1)
  const one = { ...policy, outside_for_seconds: 90 }
  expect(rulesSent(state.puts[0])).toEqual([[deviceId, one], [spareId, one]])
  expect(state.errors).toEqual([])
})

test("someone who may only read a fence sees each device's own rule", async ({ page }) => {
  const state = await setup(page, { view: true, manage: false, activate: false })
  ownRules(state)
  await page.goto(`${path}/${fenceId}`)
  const rules = page.getByRole("list", { name: "Rules by device" })
  await expect(rules.getByRole("listitem").filter({ hasText: "Tracker" })).toContainText("60 s")
  await expect(rules.getByRole("listitem").filter({ hasText: "Spare" })).toContainText("600 s")
  await expect(page.getByText("Outside duration")).toHaveCount(0)
  await accessible(page)
  expect(state.errors).toEqual([])
})

/** Takes a device off the fence in the picker. */
async function takeOff(page: Page, device: string) {
  await page.getByRole("combobox", { name: /Assigned GPS devices/ }).click()
  await page.getByRole("option", { name: device }).click()
  await page.keyboard.press("Escape")
}
const bothDevices = (page: Page) =>
  page.route("**/location-bindings", (route) => route.fulfill({ json: { data: [{ device_uuid: deviceId, device_name: "Tracker" }, { device_uuid: spareId, device_name: "Spare" }] } }))

for (const refused of [false, true]) {
  test(`a device taken off a fence stays off the form ${refused ? "when the runtime refused to turn its rule off" : "while its rule is turned off"}`, async ({ page }) => {
    const state = await setup(page)
    ownRules(state)
    state.refuseRemovals = refused
    await bothDevices(page)
    await page.goto(`${path}/${fenceId}`)
    await takeOff(page, "Spare")
    await save(page).click()
    await expect(page).toHaveURL(/activation=b1$/)
    const picker = page.getByRole("combobox", { name: /Assigned GPS devices/ })
    const removal = page.getByRole("region", { name: "Activation status" }).getByRole("row", { name: /Spare/ })
    const isOff = async () => {
      await expect(picker).toContainText("1 selected")
      // One device is left, so one rule is: the other's does not count any more.
      await expect(page.getByRole("list", { name: "Rules by device" })).toHaveCount(0)
      await expect(page.getByLabel("Outside duration")).toHaveValue("60")
      await expect(page.getByText("Unsaved changes")).toHaveCount(0)
      await expect(removal).toContainText("Turn the rule off")
      await expect(removal).toContainText(refused ? "Failed" : "Succeeded")
    }
    await isOff()
    // Opened again at this address, and from the list, which says nothing of the activation.
    await page.reload()
    await isOff()
    await page.goto(`${path}/${fenceId}`)
    await expect(picker).toContainText("1 selected")
    await name(page).fill("Yard east")
    await save(page).click()
    await expect.poll(() => state.puts.length).toBe(2)
    expect(rulesSent(state.puts[1])).toEqual([[deviceId, policy]])
    expect(state.errors).toEqual([])
  })
}

test("a device whose rule could not be turned on stays on the form", async ({ page }) => {
  const state = await setup(page)
  ownRules(state)
  state.fence.assignments[1].status = "failed"
  state.activation = {
    uuid: "b1", geofence_revision: 1, status: "partial_failure", created_at: stamp, updated_at: stamp,
    items: [{ id: 2, assignment_uuid: "a2", device_uuid: spareId, operation_uuid: "o2", target: "active", status: "failed", diagnostic: "binding_changed" }],
  }
  await bothDevices(page)
  await page.goto(`${path}/${fenceId}?activation=b1`)
  await expect(page.getByRole("combobox", { name: /Assigned GPS devices/ })).toContainText("2 selected")
  await expect(page.getByRole("list", { name: "Rules by device" }).getByRole("listitem")).toHaveCount(2)
  expect(state.errors).toEqual([])
})

const paged = (data: unknown[], page: number, total: number) => ({ data, meta: { current_page: page, last_page: Math.ceil(total / 25), total } })

test("the list and a fence's events reach past the API's first page", async ({ page }) => {
  const state = await setup(page)
  const fences = Array.from({ length: 26 }, (_, index) => ({ ...state.fence, uuid: `31111111-1111-4111-8111-${String(index + 1).padStart(12, "0")}`, name: `Fence ${String(index + 1).padStart(2, "0")}` }))
  await page.route("**/geofences?*", (route) => {
    const at = Number(new URL(route.request().url()).searchParams.get("page") ?? 1)
    return route.fulfill({ json: paged(fences.slice((at - 1) * 25, at * 25), at, fences.length) })
  })
  const event = (index: number) => ({ uuid: `e${index}`, type: index > 25 ? "exited" : "entered", device_uuid: deviceId, occurred_at: stamp })
  await page.route("**/events?*", (route) => {
    const at = Number(new URL(route.request().url()).searchParams.get("page") ?? 1)
    return route.fulfill({ json: paged(Array.from({ length: at === 1 ? 25 : 1 }, (_, index) => event((at - 1) * 25 + index + 1)), at, 26) })
  })
  await page.goto(path)
  await page.getByRole("textbox", { name: "Search geofences" }).or(page.getByRole("searchbox", { name: "Search geofences" })).fill("Fence 26")
  await expect(page.getByRole("link", { name: "Fence 26" })).toBeVisible()

  await page.goto(`${path}/${fenceId}`)
  await expect(page.getByText("entered").first()).toBeVisible()
  await page.getByRole("button", { name: "Next" }).click()
  await expect(page.getByText("exited")).toBeVisible()
  expect(state.errors).toEqual([])
})

async function accessible(page: Page) {
  // Colour fades would read as low contrast while they run.
  await page.waitForFunction(() => document.getAnimations().every((animation) => animation.playState !== "running" || animation.effect?.getComputedTiming().iterations === Infinity))
  expect((await new AxeBuilder({ page }).exclude(".maplibregl-map").analyze()).violations).toEqual([])
}

test("the list says each device's state in words and keeps its search in the address", async ({ page }) => {
  const state = await setup(page)
  state.fence.assignments = [
    { ...state.fence.assignments[0], uuid: "a1", status: "active" },
    { ...state.fence.assignments[0], uuid: "a2", status: "failed", device: { uuid: "22222222-1111-4111-8111-111111111111", name: "Spare" } },
  ]
  await page.goto(path)
  const row = page.getByRole("row", { name: /Yard/ })
  await expect(row).toContainText("Tracker Active")
  await expect(row).toContainText("Spare Failed")
  await accessible(page)
  await page.getByRole("searchbox", { name: "Search geofences" }).or(page.getByRole("textbox", { name: "Search geofences" })).fill("spare")
  await expect(page).toHaveURL(/search=spare/)
  await page.reload()
  await expect(page.getByRole("link", { name: "Yard" })).toBeVisible()
  expect(state.errors).toEqual([])
})

test("a saved fence lists its activation and events by device, and a failed device can be retried", async ({ page }) => {
  const state = await setup(page)
  const batch = {
    uuid: "b1", geofence_revision: 1, status: "partial_failure", created_at: stamp, updated_at: stamp,
    items: [
      { id: 1, assignment_uuid: "a1", device_uuid: deviceId, operation_uuid: "o1", target: "active", status: "failed", diagnostic: "The runtime did not answer." },
      { id: 2, assignment_uuid: "a2", device_uuid: "22222222-1111-4111-8111-111111111111", operation_uuid: "o2", target: "inactive", status: "applied", diagnostic: null },
    ],
  }
  await page.route("**/activations/b1", (route) => route.fulfill({ json: { data: batch } }))
  await page.route("**/activations/b1/items/1/retry", (route) => {
    batch.status = "succeeded"
    batch.items[0] = { ...batch.items[0], status: "applied", diagnostic: null as unknown as string }
    return route.fulfill({ json: { data: batch } })
  })
  const event = (index: number, type: string) => ({ uuid: `e${index}`, type, device_uuid: deviceId, occurred_at: new Date(Date.now() - index * 3_600_000).toISOString() })
  await page.route("**/events?*", (route) => route.fulfill({ json: paged([event(1, "wandering_started"), event(2, "exited"), event(3, "entered")], 1, 3) }))
  await page.goto(`${path}/${fenceId}?activation=b1`)

  const activation = page.getByRole("region", { name: "Activation status" })
  await expect(activation.getByText("Partly failed")).toBeVisible()
  const failed = activation.getByRole("row", { name: /Tracker/ })
  await expect(failed).toContainText("Failed")
  await expect(failed).toContainText("The runtime did not answer.")
  await expect(activation.getByRole("button", { name: /^Actions for / })).toHaveCount(1)

  const events = page.getByRole("region", { name: "Event history" })
  const latest = events.getByRole("row", { name: /Wandering started/ })
  await expect(latest.locator("time")).toHaveText("1 h ago")
  await expect(latest.locator("time")).toHaveAttribute("title", /\d{2}:\d{2}/)
  await expect(latest.getByRole("link", { name: "Tracker" })).toHaveAttribute("href", new RegExp(`/devices/${deviceId}$`))
  await expect(events.getByText("3 events")).toBeVisible()
  await accessible(page)

  await activation.getByRole("button", { name: "Actions for Tracker" }).click()
  await page.getByRole("menuitem", { name: "Retry activation" }).click()
  await expect(activation.getByText("Succeeded")).toBeVisible()
  await expect(activation.getByText("Applied")).toHaveCount(2)
  expect(state.errors).toEqual([])
})

test("an activation that cannot be read any more says so, with what was read last", async ({ page }) => {
  const state = await setup(page)
  let reads = 0
  await page.route("**/activations/b1", (route) =>
    ++reads === 1
      ? route.fulfill({ json: { data: { uuid: "b1", geofence_revision: 1, status: "pending", created_at: stamp, updated_at: stamp, items: [
          { id: 1, assignment_uuid: "a1", device_uuid: deviceId, operation_uuid: "o1", target: "active", status: "pending", diagnostic: null },
        ] } } })
      : route.fulfill({ status: 500, json: { message: "The activation could not be read." } }),
  )
  await page.goto(`${path}/${fenceId}?activation=b1`)
  const activation = page.getByRole("region", { name: "Activation status" })
  await expect(activation.getByRole("row", { name: /Tracker/ })).toContainText("Pending")
  await expect(activation.getByText("The activation could not be read.")).toBeVisible({ timeout: 20_000 })
  await expect(activation.getByRole("row", { name: /Tracker/ })).toContainText("Pending")
  expect(state.errors).toEqual([])
})

/** Holds the save until released. */
async function holdSave(page: Page, method: "POST" | "PUT") {
  let release = () => {}
  const held = new Promise<void>((resolve) => (release = resolve))
  await page.route(method === "POST" ? "**/geofences" : `**/geofences/${fenceId}`, async (route) => {
    if (route.request().method() === method) await held
    await route.fallback()
  })
  return release
}

test("edits made while a fence is saved stay, unsaved", async ({ page }) => {
  const state = await setup(page)
  await page.goto(`${path}/${fenceId}`)
  await name(page).fill("Yard east")
  const release = await holdSave(page, "PUT")
  await save(page).click()
  await expect(page.getByRole("button", { name: "Saving and activating…" })).toBeVisible()
  await name(page).fill("Yard east, widened")
  await page.getByLabel("Outside duration").fill("90")
  release()
  await expect(page.getByText("Geofence saved and activation started")).toBeVisible()
  await expect(page).toHaveURL(/activation=b1/)
  await expect(name(page)).toHaveValue("Yard east, widened")
  await expect(page.getByLabel("Outside duration")).toHaveValue("90")
  await expect(page.getByText("Unsaved changes")).toBeVisible()
  await expect(page.getByRole("alertdialog")).toHaveCount(0)
  // Saved next, on top of the revision just made.
  await save(page).click()
  await expect.poll(() => state.puts.map((put) => [put.expected_revision, put.name])).toEqual([[1, "Yard east"], [2, "Yard east, widened"]])
  await expect(page.getByText("Unsaved changes")).toHaveCount(0)
  expect(state.errors).toEqual([])
})

test("leaving a fence while it saves does not bring the person back to it", async ({ page }) => {
  const state = await setup(page)
  await page.goto(`${path}/${fenceId}`)
  await name(page).fill("Yard east")
  const release = await holdSave(page, "PUT")
  await save(page).click()
  await expect(page.getByRole("button", { name: "Saving and activating…" })).toBeVisible()
  await page.getByRole("link", { name: /Geofences$/ }).first().click()
  await page.getByRole("button", { name: "Discard and leave" }).click()
  await page.getByRole("link", { name: "New geofence" }).or(page.getByRole("button", { name: "New geofence" })).first().click()
  await name(page).fill("Dock")
  release()
  await expect(page.getByText("Geofence saved and activation started")).toBeVisible()
  await expect(page).toHaveURL(/\/geofences\/new$/)
  await expect(name(page)).toHaveValue("Dock")
  // And what they type here is still theirs to lose: leaving asks.
  await page.getByRole("link", { name: /Geofences$/ }).first().click()
  await expect(page.getByRole("alertdialog")).toBeVisible()
  expect(state.errors).toEqual([])
})

test("edits made while a new fence is saved stay with the fence it became", async ({ page }) => {
  const state = await setup(page)
  await drawDock(page)
  const release = await holdSave(page, "POST")
  await save(page).click()
  await expect(page.getByRole("button", { name: "Saving and activating…" })).toBeVisible()
  await name(page).fill("Dock, north")
  release()
  await expect(page).toHaveURL(/\/geofences\/32222222-2222-4222-8222-222222222222\?activation=b1$/)
  await expect(page.getByText("Revision 1", { exact: true })).toBeVisible()
  await expect(name(page)).toHaveValue("Dock, north")
  await expect(page.getByText("Unsaved changes")).toBeVisible()
  await expect(page.getByRole("alertdialog")).toHaveCount(0)
  expect(state.created?.name).toBe("Dock")
  expect(state.errors).toEqual([])
})

for (const [who, devices] of [
  ["only view devices", { view: true, manage: false, activate: false }],
  ["not turn devices on", { view: true, manage: true, activate: false }],
] as const) {
  test(`someone who may ${who} reads a fence, and is offered no change to it`, async ({ page }) => {
    const state = await setup(page, devices)
    await page.route("**/activations/b1", (route) => route.fulfill({ json: { data: { uuid: "b1", geofence_revision: 1, status: "failed", created_at: stamp, updated_at: stamp, items: [
      { id: 1, assignment_uuid: "a1", device_uuid: deviceId, operation_uuid: "o1", target: "active", status: "failed", diagnostic: "The runtime did not answer." },
    ] } } }))
    await page.goto(path)
    await expect(page.getByRole("link", { name: "Yard" })).toBeVisible()
    await expect(page.getByRole("link", { name: "New geofence" })).toHaveCount(0)
    await page.goto(`${path}/${fenceId}?activation=b1`)
    const fence = page.getByRole("region", { name: "Fence and automation" })
    await expect(fence.getByRole("link", { name: "Tracker" })).toBeVisible()
    await expect(fence.getByText("60 seconds")).toBeVisible()
    await expect(page.getByRole("region", { name: "Activation status" }).getByRole("row", { name: /Tracker/ })).toContainText("Failed")
    await expect(save(page)).toHaveCount(0)
    await expect(page.getByRole("button", { name: "Add point" })).toHaveCount(0)
    await expect(page.getByRole("button", { name: /^Geofence point/ })).toHaveCount(0)
    await expect(page.getByRole("button", { name: /^Actions for / })).toHaveCount(0)
    await accessible(page)
    // The address of a new one says why there is no form.
    await page.goto(`${path}/new`)
    await expect(page.getByText("You cannot add geofences")).toBeVisible()
    await expect(name(page)).toHaveCount(0)
    expect(state.errors).toEqual([])
  })
}

test("a field's unit is read out with it", async ({ page }) => {
  await setup(page)
  await page.goto(`${path}/${fenceId}`)
  await expect(page.getByRole("spinbutton", { name: "Outside duration" })).toHaveAccessibleDescription("seconds")
  await expect(page.getByRole("spinbutton", { name: "Maximum report gap" })).toHaveAccessibleDescription("seconds")
  await expect(page.getByRole("spinbutton", { name: "Boundary uncertainty" })).toHaveAccessibleDescription("metres")
})

test("a fence that does not load offers to try again, not an empty form", async ({ page }) => {
  const state = await setup(page)
  let refused = true
  await page.route(`**/api/**/geofences/${fenceId}`, (route) => (refused ? route.fulfill({ status: 500, json: { message: "Server Error" } }) : route.fallback()))
  await page.goto(`${path}/${fenceId}`)
  await expect(page.getByText("Could not load this geofence")).toBeVisible()
  await expect(save(page)).toHaveCount(0)
  refused = false
  await page.getByRole("button", { name: "Try again" }).click()
  await expect(name(page)).toHaveValue("Yard")
  expect(state.errors).toEqual([])
})

test("the device picker tells assistive technology which devices are chosen", async ({ page }) => {
  const state = await setup(page)
  await page.goto(`${path}/new`)
  const picker = page.getByRole("combobox", { name: /Assigned GPS devices/ })
  await picker.click()
  const option = page.getByRole("option", { name: "Tracker" })
  await expect(option).toHaveAttribute("aria-checked", "false")
  await option.click()
  await expect(option).toHaveAttribute("aria-checked", "true")
  await expect(picker).toContainText("1 selected")
  await option.click()
  await expect(option).toHaveAttribute("aria-checked", "false")
  expect(state.errors).toEqual([])
})

test("the map's attribution stays readable in the dark theme", async ({ page }) => {
  const state = await setup(page)
  await page.addInitScript(() => localStorage.setItem("theme", "dark"))
  await page.goto(`${path}/${fenceId}`)
  await expect(page.locator("html")).toHaveClass(/dark/)
  const attribution = page.locator(".maplibregl-ctrl-attrib")
  await expect(attribution).toBeVisible()
  await expect(attribution).toHaveCSS("color", "rgba(0, 0, 0, 0.75)")
  expect(state.errors).toEqual([])
})
