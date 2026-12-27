import { test, expect, type Page } from "@playwright/test"

/** The geofence editor (spec 005) against a mocked API: saving over a newer revision, and the map view. */
const org = "08b842d4-dbe9-44b7-a82f-8409bf31401a"
const fenceId = "31111111-1111-4111-8111-111111111111"
const deviceId = "21111111-1111-4111-8111-111111111111"
const path = `/organizations/${org}/geofences`
const policy = { outside_for_seconds: 60, max_gap_seconds: 45, minimum_samples: 2, uncertainty_metres: 2 }
const stamp = "2026-10-01T00:00:00Z"

async function setup(page: Page) {
  const fence = {
    uuid: fenceId, name: "Yard", revision: 1, created_at: stamp, updated_at: stamp,
    geometry: { type: "Polygon", coordinates: [[[-114.001, 50.999], [-113.999, 50.999], [-113.999, 51.001], [-114.001, 50.999]]] },
    assignments: [{ uuid: "a1", status: "applied", policy, device: { uuid: deviceId, name: "Tracker" } }],
  }
  const made = "32222222-2222-4222-8222-222222222222"
  const state = { fence, created: undefined as typeof fence | undefined, puts: [] as { expected_revision: number; name: string }[], errors: [] as string[] }
  page.on("pageerror", (error) => state.errors.push(error.message))
  const organization = { uuid: org, name: "Acme", slug: "acme", capabilities: { devices: { view: true, manage: true } } }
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
      state.created = { ...fence, uuid: made, name: body.name, geometry: body.geometry }
      return json({ data: state.created, activation: { uuid: "b1", geofence_revision: 1, status: "succeeded", items: [], created_at: stamp, updated_at: stamp } })
    }
    if (url.endsWith(`/geofences/${made}`)) return json({ data: state.created })
    if (url.endsWith(`/geofences/${fenceId}`) && request.method() === "PUT") {
      const body = request.postDataJSON()
      state.puts.push(body)
      if (body.expected_revision !== state.fence.revision) return json({ message: "The geofence changed. Reload before saving." }, 409)
      state.fence = { ...state.fence, name: body.name, revision: state.fence.revision + 1 }
      return json({ data: state.fence, activation: { uuid: "b1", geofence_revision: state.fence.revision, status: "succeeded", items: [], created_at: stamp, updated_at: stamp } })
    }
    if (url.endsWith(`/geofences/${fenceId}`)) return json({ data: state.fence })
    if (url.endsWith("/geofences")) return json({ data: [state.fence], meta: { current_page: 1, last_page: 1, total: 1 } })
    if (url.includes("/activations/")) return json({ data: { uuid: "b1", geofence_revision: state.fence.revision, status: "succeeded", items: [], created_at: stamp, updated_at: stamp } })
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

test("a new fence is saved without a question, and Back gives an empty form", async ({ page }) => {
  const state = await setup(page)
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
