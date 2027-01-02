import { test, expect, type Page, type Route } from "@playwright/test"
import AxeBuilder from "@axe-core/playwright"

// Spec 009 PR 6: Devices → Hierarchy with a mocked API. An empty organization starts from a
// preset, builds a branch, moves it after reading the impact, and places a parameter apart
// from its device, renaming it past a leaf name clash. PR 7: an entity's history, what was in
// its branch at a past time, and where a device has been.
const org = "08b842d4-dbe9-44b7-a82f-8409bf31401a"
const deviceId = "11111111-1111-4111-8111-111111111111"
const parameterId = "22222222-2222-4222-8222-222222222222"
const configuration = "44444444-4444-4444-8444-444444444444"

type Row = {
  uuid: string
  name: string
  path_name: string
  type: { key: string; name: string }
  parent_uuid: string | null
}

const site = { key: "site", name: "Site", top_level: true, parent_type_keys: [] as string[], accepts_devices: true, carries_timezone: true, carries_location: true }
const presetTypes = [
  { key: "building", name: "Building", top_level: true, parent_type_keys: ["site"], accepts_devices: true, carries_timezone: false, carries_location: true },
  { key: "floor", name: "Floor", top_level: false, parent_type_keys: ["building"], accepts_devices: true, carries_timezone: false, carries_location: false },
  { key: "zone", name: "Zone", top_level: false, parent_type_keys: ["floor"], accepts_devices: true, carries_timezone: false, carries_location: false },
]
const typeView = (type: typeof site, count: number) => ({
  uuid: `type-${type.key}`,
  member_type_keys: [],
  naming: null,
  preset_keys: type.key === "site" ? [] : ["buildings"],
  entities_count: count,
  ...type,
})
const pathName = (name: string) => name.replace(/[^A-Za-z0-9]+(.)?/g, (_, next: string | undefined) => (next ?? "").toUpperCase()).replace(/^./, (c) => c.toUpperCase())

async function setup(page: Page) {
  const state = {
    applied: false,
    entities: [] as Row[],
    moved: null as null | { uuid: string; parent: string | null },
    placed: null as null | { entity: string; leaf: string },
    branchAt: null as null | string,
  }
  const errors: string[] = []
  page.on("pageerror", (error) => errors.push(error.message))
  const pathOf = (row: Row): string => {
    const parent = state.entities.find((candidate) => candidate.uuid === row.parent_uuid)
    return parent ? `${pathOf(parent)}/${row.path_name}` : row.path_name
  }
  const summary = (row: Row) => ({
    ...row,
    path: pathOf(row),
    depth: pathOf(row).split("/").length - 1,
    children_count: state.entities.filter((child) => child.parent_uuid === row.uuid).length,
    archived_at: null,
  })
  const ancestors = (row: Row): { uuid: string; name: string; path_name: string }[] => {
    const parent = state.entities.find((candidate) => candidate.uuid === row.parent_uuid)
    return parent ? [...ancestors(parent), { uuid: parent.uuid, name: parent.name, path_name: parent.path_name }] : []
  }
  const detail = (row: Row) => ({
    ...summary(row),
    ancestors: ancestors(row),
    description: null,
    timezone: row.type.key === "site" ? "Europe/Berlin" : null,
    effective_timezone: "Europe/Berlin",
    address: null,
    latitude: null,
    longitude: null,
    attributes: {},
    outside_rules: [],
    created_at: "2026-11-01T00:00:00Z",
    updated_at: "2026-11-01T00:00:00Z",
  })
  const page1 = (data: unknown[]) => ({ data, meta: { current_page: 1, last_page: 1, per_page: 100, total: data.length } })
  const context = {
    uuid: org,
    name: "Acme",
    slug: "acme",
    capabilities: {
      devices: { view: true, manage: true, command: true },
      entities: { view: true, manage: true, manage_types: true },
    },
  }

  await page.route("**/api/**", async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname
    const method = request.method()
    const body = request.postDataJSON?.() ?? null
    const json = (data: unknown, status = 200) =>
      route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) })
    if (path === "/api/v1/me")
      return json({
        data: {
          id: 1,
          name: "Operator",
          email: "operator@example.test",
          email_verified_at: "2026-01-01",
          capabilities: { platform_administration: false },
          organizations: [context],
        },
      })
    if (path.endsWith("/context")) return json({ data: context })
    if (path.endsWith("/entity-types"))
      return json({
        data: [site, ...(state.applied ? presetTypes : [])].map((type) =>
          typeView(type, state.entities.filter((row) => row.type.key === type.key).length),
        ),
      })
    if (path.endsWith("/entity-presets"))
      return json({
        data: [
          {
            key: "buildings",
            name: "Buildings",
            description: "Sites, buildings, floors and zones.",
            version: 1,
            types: presetTypes.map((type) => ({ key: type.key, name: type.name, outcome: state.applied ? "present" : "add" })),
          },
        ],
      })
    if (path.endsWith("/entity-presets/buildings/apply")) {
      state.applied = true
      return json({ data: { added: presetTypes.map((type) => type.key), merged: ["site"] } })
    }
    if (path.endsWith("/entities/path-name-suggestion"))
      return json({ data: { path_name: pathName(url.searchParams.get("name") ?? "") } })
    if (path.endsWith("/entities/search")) {
      const q = (url.searchParams.get("q") ?? "").toLowerCase()
      return json(page1(state.entities.filter((row) => row.name.toLowerCase().includes(q) || pathOf(row).toLowerCase().includes(q)).map(summary)))
    }
    if (path.endsWith("/entities") && method === "POST") {
      const all = [site, ...presetTypes]
      const type = all.find((candidate) => candidate.key === body.type_key)!
      const row: Row = {
        uuid: `00000000-0000-4000-8000-${String(state.entities.length + 1).padStart(12, "0")}`,
        name: body.name,
        path_name: body.path_name || pathName(body.name),
        type: { key: type.key, name: type.name },
        parent_uuid: body.parent_uuid ?? null,
      }
      state.entities.push(row)
      return json({ data: detail(row) }, 201)
    }
    if (path.endsWith("/entities")) {
      const parent = url.searchParams.get("parent")
      return json(page1(state.entities.filter((row) => row.parent_uuid === parent).map(summary)))
    }
    const entity = path.match(/\/entities\/([0-9a-f-]{36})(\/.*)?$/)
    if (entity) {
      const row = state.entities.find((candidate) => candidate.uuid === entity[1])
      if (!row) return json({ message: "Not found." }, 404)
      const rest = entity[2] ?? ""
      if (rest === "/move-impact")
        return json({
          data: { entities: 2, devices: 1, devices_changing_site: 1, devices_changing_timezone: 0, applications: [] },
        })
      if (rest === "/move") {
        row.parent_uuid = body.parent_uuid
        state.moved = { uuid: row.uuid, parent: body.parent_uuid }
        return json({ data: detail(row) })
      }
      if (rest === "/points")
        return json({
          data: state.placed
            ? [
                {
                  leaf_name: state.placed.leaf,
                  path: `${pathOf(row)}/${state.placed.leaf}`,
                  relative_path: state.placed.leaf,
                  device: { uuid: deviceId, name: "Energy meter" },
                  parameter: { uuid: parameterId, key: "temperature", label: "Temperature", unit: "°C" },
                  via: "parameter_placement",
                  state: "placed",
                  latest: { value: 21.5, quality: "good", observed_at: new Date().toISOString(), received_at: new Date().toISOString() },
                },
              ]
            : [],
          meta: { current_page: 1, last_page: 1, per_page: 50, total: state.placed ? 1 : 0 },
        })
      if (rest === "/devices") return json(page1([]))
      if (rest === "/history") {
        const ref = (uuid: string, name: string, path: string) => ({ uuid, name, path })
        const user = { id: 1, name: "Ana Silva" }
        const device = { uuid: deviceId, name: "Energy meter" }
        return json(
          page1([
            { id: "change:4:moved", kind: "moved", at: "2026-11-20T10:00:00Z", user, old_parent: ref("p", "Packaging", "Plant/Packaging"), new_parent: ref("a", "Assembly", "Plant/Assembly"), old_path_name: null, new_path_name: null, old_type: null, new_type: null },
            { id: "change:3:renamed", kind: "renamed", at: "2026-11-19T10:00:00Z", user, old_parent: null, new_parent: null, old_path_name: "Line2", new_path_name: "Bottling", old_type: null, new_type: null },
            { id: "placement:2:device_placed", kind: "device_placed", at: "2026-11-18T10:00:00Z", user, entity: ref(row.uuid, row.name, pathOf(row)), device, end_reason: null },
            { id: "change:1:created", kind: "created", at: "2026-11-17T10:00:00Z", user, old_parent: null, new_parent: ref("p", "Packaging", "Plant/Packaging"), old_path_name: null, new_path_name: "Line2", old_type: null, new_type: { key: "zone", name: "Zone" } },
            { id: "placement:1:device_placed", kind: "device_placed", at: null, user: null, entity: ref(row.uuid, row.name, pathOf(row)), device: { uuid: "33333333-3333-4333-8333-333333333333", name: "Old pump" }, end_reason: null },
          ]),
        )
      }
      if (rest === "/branch-at") {
        state.branchAt = url.searchParams.get("time")
        return json({
          data: [{ kind: "device", device: { uuid: deviceId, name: "Energy meter" }, entity: { uuid: row.uuid, name: row.name, path: pathOf(row) }, parameter_key: null, leaf_name: null, started_at: "2026-11-18T10:00:00Z", ended_at: null }],
          meta: { current_page: 1, last_page: 1, per_page: 50, total: 1, existed: true },
        })
      }
      if (rest === "/memberships") return json({ data: { groups: [], members: [] } })
      return json({ data: detail(row) })
    }
    if (path.endsWith(`/parameters/${parameterId}/placement`) && method === "PUT") {
      // Zone A already has a point named temperature: the first try clashes.
      if (body.leaf_name === "temperature" || !body.leaf_name)
        return json(
          { message: "The leaf name is taken here.", errors: { leaf_name: ["Zone A already has a point named temperature. Choose another leaf name."] } },
          422,
        )
      state.placed = { entity: body.entity_uuid, leaf: body.leaf_name }
      const target = state.entities.find((candidate) => candidate.uuid === body.entity_uuid)!
      return json({
        data: {
          uuid: "pp-1",
          parameter_uuid: parameterId,
          parameter_key: "temperature",
          leaf_name: body.leaf_name,
          path: `${pathOf(target)}/${body.leaf_name}`,
          entity: { uuid: target.uuid, name: target.name, path: pathOf(target) },
          started_at: new Date().toISOString(),
          ended_at: null,
        },
      })
    }
    if (path.endsWith("/measurements/latest"))
      return json({
        data: [
          {
            parameter_uuid: parameterId,
            key: "temperature",
            label: "Temperature",
            data_type: "number",
            unit: "°C",
            value: 21.5,
            quality: "good",
            observed_at: new Date().toISOString(),
            received_at: new Date().toISOString(),
            historical: false,
          },
        ],
        presence: "online",
      })
    if (path.endsWith(`/devices/${deviceId}/place-history`))
      return json(
        page1([
          { id: "placement:2:device_removed", kind: "device_removed", at: "2026-11-20T10:00:00Z", user: { id: 1, name: "Ana Silva" }, entity: { uuid: "e1", name: "Line 1", path: "Plant/Packaging/Line1" }, device: { uuid: deviceId, name: "Energy meter" }, end_reason: "unplaced" },
          { id: "placement:2:device_placed", kind: "device_placed", at: "2026-11-18T10:00:00Z", user: { id: 1, name: "Ana Silva" }, entity: { uuid: "e1", name: "Line 1", path: "Plant/Packaging/Line1" }, device: { uuid: deviceId, name: "Energy meter" }, end_reason: null },
        ]),
      )
    if (path.endsWith(`/devices/${deviceId}`))
      return json({
        data: {
          uuid: deviceId,
          code: "em-1",
          name: "Energy meter",
          lifecycle: "active",
          deployment_status: "applied",
          deployment_generation: 1,
          state_revision: 1,
          presence: "online",
          applied_configuration_uuid: configuration,
          last_applied_configuration_uuid: configuration,
          retention: { days: 90, source: "platform" },
          entity: null,
          parameter_placements: [],
          configurations: [],
        },
      })
    if (path.endsWith("/devices")) return json(page1([]))
    return json(page1([]))
  })
  return { state, errors }
}

async function create(page: Page, button: string, type: string | null, name: string) {
  await page.getByRole("button", { name: button, exact: true }).first().click()
  const sheet = page.getByRole("dialog")
  if (type) {
    await sheet.getByRole("combobox", { name: "Type" }).click()
    await page.getByRole("option", { name: type, exact: true }).click()
  }
  await sheet.getByLabel("Name", { exact: true }).fill(name)
  await expect(sheet.getByText(`Leave it empty to use ${pathName(name)}.`)).toBeVisible()
  await sheet.getByRole("button", { name: "Create", exact: true }).click()
  await expect(page.getByRole("heading", { level: 1, name })).toBeVisible()
}

test("an empty organization starts from a preset, builds a branch and moves it after reading the impact", async ({ page }) => {
  const { state, errors } = await setup(page)
  await page.goto(`/organizations/${org}/hierarchy`)
  // Only the Site type and no entities: the page offers presets first.
  await expect(page.getByRole("heading", { name: "Start from a preset" })).toBeVisible()
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])
  await page.getByRole("button", { name: "Use Buildings" }).click()
  await expect(page.getByText("Nothing in the hierarchy yet", { exact: true })).toBeVisible()
  expect(state.applied).toBe(true)

  // Build Riverside plant (site) → North hall (building) → Floor 3 (floor).
  await create(page, "New entity", "Site", "Riverside plant")
  await create(page, "Add inside", "Building", "North hall")
  await create(page, "Add inside", null, "Floor 3")
  // The header names the path name; the breadcrumb leads back up through the ancestors.
  await expect(page.locator("header").getByText("Floor3", { exact: true })).toBeVisible()
  const trail = page.getByRole("navigation", { name: "breadcrumb" })
  await expect(trail.getByRole("link", { name: "Riverside plant" })).toBeVisible()
  await expect(trail.getByRole("link", { name: "North hall" })).toBeVisible()

  // The tree opens a level at a time and answers the arrow keys.
  await page.goto(`/organizations/${org}/hierarchy`)
  const tree = page.getByRole("treegrid", { name: "Hierarchy" })
  const plant = tree.getByRole("row", { name: /Riverside plant/ })
  await plant.focus()
  await page.keyboard.press("ArrowRight")
  await expect(tree.getByRole("row", { name: /North hall/ })).toBeVisible()
  await page.keyboard.press("ArrowRight")
  await expect(tree.getByRole("row", { name: /North hall/ })).toBeFocused()
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])

  // A second building, then move North hall's floor under it: the impact shows first.
  await page.goto(`/organizations/${org}/hierarchy/${state.entities[0]!.uuid}`)
  await create(page, "Add inside", "Building", "South hall")
  const floor = state.entities.find((row) => row.name === "Floor 3")!
  await page.goto(`/organizations/${org}/hierarchy/${floor.uuid}/details`)
  await page.getByRole("button", { name: "More actions for Floor 3" }).click()
  await page.getByRole("menuitem", { name: "Move…" }).click()
  const dialog = page.getByRole("dialog", { name: "Move Floor 3" })
  await dialog.getByRole("combobox", { name: "Move under" }).click()
  await page.getByRole("combobox", { name: "Search move under" }).fill("South")
  await page.getByRole("option", { name: /^South hall/ }).click()
  await expect(dialog.getByText("Floor 3 and 1 entity below it get new paths.")).toBeVisible()
  await expect(dialog.getByText("1 device changes site.")).toBeVisible()
  await dialog.getByRole("button", { name: "Move", exact: true }).click()
  await expect(trail.getByRole("link", { name: "South hall" })).toBeVisible()
  expect(state.moved?.parent).toBe(state.entities.find((row) => row.name === "South hall")!.uuid)
  expect(errors).toEqual([])
})

test("a parameter is placed apart from its device, renamed past a leaf name clash", async ({ page }) => {
  const { state, errors } = await setup(page)
  state.applied = true
  state.entities.push(
    { uuid: "00000000-0000-4000-8000-000000000001", name: "Riverside plant", path_name: "RiversidePlant", type: { key: "site", name: "Site" }, parent_uuid: null },
    { uuid: "00000000-0000-4000-8000-000000000002", name: "Zone A", path_name: "ZoneA", type: { key: "zone", name: "Zone" }, parent_uuid: "00000000-0000-4000-8000-000000000001" },
  )
  await page.goto(`/organizations/${org}/devices/${deviceId}/data`)
  await page.getByRole("button", { name: "Place Temperature" }).click()
  const dialog = page.getByRole("dialog", { name: "Place Temperature" })
  await dialog.getByRole("combobox", { name: "Place" }).click()
  await page.getByRole("combobox", { name: "Search place" }).fill("Zone")
  await page.getByRole("option", { name: /^Zone A/ }).click()
  await dialog.getByRole("button", { name: "Place", exact: true }).click()
  await expect(dialog.getByText("Zone A already has a point named temperature. Choose another leaf name.", { exact: true })).toBeVisible()
  await dialog.getByLabel("Leaf name").fill("SupplyTemperature")
  await dialog.getByRole("button", { name: "Place", exact: true }).click()
  await expect(dialog).toBeHidden()
  expect(state.placed).toEqual({ entity: "00000000-0000-4000-8000-000000000002", leaf: "SupplyTemperature" })

  // Zone A's points list it under its new name, with its value.
  await page.goto(`/organizations/${org}/hierarchy/00000000-0000-4000-8000-000000000002`)
  await expect(page.getByText("SupplyTemperature", { exact: true })).toBeVisible()
  await expect(page.getByRole("cell", { name: /21\.5/ })).toBeVisible()
  for (const scheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme: scheme })
    expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])
  }
  expect(errors).toEqual([])
})

test("an entity's history and its branch at a past time; a device's places over time", async ({ page }) => {
  const { state, errors } = await setup(page)
  state.applied = true
  state.entities.push(
    { uuid: "00000000-0000-4000-8000-000000000001", name: "Riverside plant", path_name: "RiversidePlant", type: { key: "site", name: "Site" }, parent_uuid: null },
    { uuid: "00000000-0000-4000-8000-000000000002", name: "Bottling", path_name: "Bottling", type: { key: "zone", name: "Zone" }, parent_uuid: "00000000-0000-4000-8000-000000000001" },
  )
  await page.goto(`/organizations/${org}/hierarchy/00000000-0000-4000-8000-000000000002/history`)
  const history = page.getByRole("region", { name: "History" })
  await expect(history.getByText("Moved from Packaging to Assembly")).toBeVisible()
  await expect(history.getByText("Path name changed")).toBeVisible()
  await expect(history.getByText("Bottling", { exact: true })).toBeVisible()
  await expect(history.getByText("Energy meter placed here")).toBeVisible()
  await expect(history.getByRole("heading", { name: "Before history was kept" })).toBeVisible()
  await expect(history.getByText("Old pump placed here")).toBeVisible()

  // What was in the branch at a past time.
  const then = page.getByRole("region", { name: "What was here" })
  await expect(then.getByText("Choose a time to see what was placed here then.")).toBeVisible()
  await then.getByLabel("As of").fill("2026-11-18T12:00")
  await expect(then.getByRole("link", { name: "Energy meter" })).toBeVisible()
  // The input has no zone: the browser reads it in its own.
  expect(state.branchAt).toBe(await page.evaluate(() => new Date("2026-11-18T12:00").toISOString()))
  for (const scheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme: scheme })
    await page.waitForFunction(() => document.getAnimations().every((animation) => animation.playState !== "running"))
    expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([])
  }

  // The device's details open where the device has been.
  await page.goto(`/organizations/${org}/devices/${deviceId}`)
  await page.getByRole("button", { name: "All details" }).click()
  await page.getByRole("button", { name: "History", exact: true }).click()
  const sheet = page.getByRole("dialog", { name: "Where Energy meter has been" })
  await expect(sheet.getByText("Left Line 1: taken out of the hierarchy")).toBeVisible()
  await expect(sheet.getByText("Placed at Line 1")).toBeVisible()
  await page.waitForFunction(() => document.getAnimations().every((animation) => animation.playState !== "running"))
  expect((await new AxeBuilder({ page }).include('[role="dialog"]').analyze()).violations).toEqual([])
  expect(errors).toEqual([])
})

test("a read that fails again keeps the entity and its open form", async ({ page }) => {
  const { state } = await setup(page)
  await page.clock.install()
  state.entities.push({ uuid: "00000000-0000-4000-8000-000000000001", name: "Riverside plant", path_name: "RiversidePlant", type: { key: "site", name: "Site" }, parent_uuid: null })
  await page.goto(`/organizations/${org}/hierarchy/${state.entities[0]!.uuid}`)
  await page.getByRole("button", { name: "More actions for Riverside plant" }).click()
  await page.getByRole("menuitem", { name: "Edit" }).click()
  const name = page.getByRole("dialog").getByRole("textbox", { name: "Name", exact: true })
  await name.fill("Riverside works")

  let failed = 0
  await page.route(`**/entities/${state.entities[0]!.uuid}`, (route) => {
    failed++
    return route.fulfill({ status: 500, json: { message: "Server Error" } })
  })
  // Reconnecting reads stale data again.
  await page.clock.fastForward("00:20")
  await page.evaluate(() => { window.dispatchEvent(new Event("offline")); window.dispatchEvent(new Event("online")) })
  await expect.poll(() => failed).toBeGreaterThan(0)
  await expect(page.getByText("Could not load this entity")).toBeAttached()
  await expect(name).toHaveValue("Riverside works")
})

test("a place opens on the first page of its points and devices, whatever page another place was on", async ({ page }) => {
  const { state, errors } = await setup(page)
  state.applied = true
  const plant = { uuid: "00000000-0000-4000-8000-000000000001", name: "Riverside plant", path_name: "RiversidePlant", type: { key: "site", name: "Site" }, parent_uuid: null }
  const hall = { uuid: "00000000-0000-4000-8000-000000000002", name: "North hall", path_name: "NorthHall", type: { key: "building", name: "Building" }, parent_uuid: plant.uuid }
  state.entities.push(plant, hall)
  // The API answers a page past the last one with no rows, not with the last page.
  const paged = (rows: (at: number) => object, sizes: Record<string, number>, size: number) => (route: Route) => {
    const url = new URL(route.request().url())
    const total = sizes[url.pathname.split("/").at(-2)!]!, at = Number(url.searchParams.get("page") ?? 1)
    const data = Array.from({ length: total }, (_, index) => rows(index + 1)).slice((at - 1) * size, at * size)
    return route.fulfill({ json: { data, meta: { current_page: at, last_page: Math.max(1, Math.ceil(total / size)), per_page: size, total } } })
  }
  const sizes = { [plant.uuid]: 120, [hall.uuid]: 1 }
  await page.route(/\/entities\/[^/]+\/points\?/, paged((at) => ({
    leaf_name: `point-${at}`, path: `Plant/point-${at}`, relative_path: `point-${at}`, via: "parameter_placement", state: "placed", latest: null,
    device: { uuid: deviceId, name: "Energy meter" }, parameter: { uuid: `parameter-${at}`, key: `point-${at}`, label: `Point ${at}`, unit: null },
  }), sizes, 50))
  await page.route(/\/entities\/[^/]+\/devices\?/, paged((at) => ({
    uuid: `device-${at}`, code: `meter-${at}`, name: `Meter ${at}`, lifecycle: "active", entity: { uuid: hall.uuid, name: hall.name, path: "RiversidePlant/NorthHall" },
  }), sizes, 25))

  for (const [tab, row] of [["points", "Point"], ["devices", "Meter"]] as const) {
    await page.goto(`/organizations/${org}/hierarchy/${hall.uuid}/${tab}`)
    await expect(page.getByText(`${row} 1`, { exact: true })).toBeVisible()
    await page.getByRole("navigation", { name: "breadcrumb" }).getByRole("link", { name: "Riverside plant" }).click()
    await expect(page.getByRole("heading", { level: 1, name: "Riverside plant" })).toBeVisible()
    if (tab === "devices") await page.getByRole("tab", { name: "Devices" }).click()
    await page.getByRole("button", { name: "Next", exact: true }).click()
    await expect(page.getByText(`${row} ${tab === "points" ? 51 : 26}`, { exact: true })).toBeVisible()
    while (!page.url().includes(hall.uuid)) await page.goBack()
    await expect(page.getByRole("heading", { level: 1, name: "North hall" })).toBeVisible()
    await expect(page.getByText(`${row} 1`, { exact: true })).toBeVisible()
  }
  expect(errors).toEqual([])
})

test("devices are added to a place from others, after reading what that changes", async ({ page }, info) => {
  const { state, errors } = await setup(page)
  state.applied = true
  const plant = { uuid: "00000000-0000-4000-8000-000000000001", name: "Riverside plant", path_name: "RiversidePlant", type: { key: "site", name: "Site" }, parent_uuid: null, icon: "warehouse", color: "#0d9488" }
  const hall = { uuid: "00000000-0000-4000-8000-000000000002", name: "North hall", path_name: "NorthHall", type: { key: "building", name: "Building" }, parent_uuid: plant.uuid }
  state.entities.push(plant, hall)
  const devices = [1, 2, 3].map((n) => ({
    uuid: `device-${n}`, code: `meter-${n}`, name: `Meter ${n}`, lifecycle: "active", profile: null,
    entity: n < 3 ? null : { uuid: hall.uuid, name: hall.name, path: "RiversidePlant/NorthHall" },
  }))
  const asked: { target: string | null; devices: string[] }[] = []
  await page.route(/\/organizations\/[^/]+\/devices\?/, (route) => {
    const placed = new URL(route.request().url()).searchParams.get("placed")
    const rows = devices.filter((one) => placed === null || Boolean(one.entity) === (placed === "1"))
    return route.fulfill({ json: { data: rows, meta: { current_page: 1, last_page: 1, total: rows.length } } })
  })
  await page.route("**/device-placements**", (route) => {
    const body = route.request().postDataJSON()
    const chosen = devices.filter((one) => body.device_uuids.includes(one.uuid))
    if (!route.request().url().endsWith("/review")) asked.push({ target: body.entity_uuid, devices: body.device_uuids })
    return route.fulfill({ json: { data: {
      entity: { uuid: plant.uuid, name: plant.name, path: "RiversidePlant" }, placed: chosen.filter((one) => !one.entity).length, moved: chosen.filter((one) => one.entity).length,
      removed: 0, unchanged: 0, devices_changing_site: 0, devices_changing_timezone: 0, timezone: "Europe/Berlin", renamed: [], applications: [], refused: [],
    } } })
  })
  await page.goto(`/organizations/${org}/hierarchy/${plant.uuid}/devices`)
  await page.getByRole("button", { name: "Add devices" }).first().click()
  const dialog = page.getByRole("dialog", { name: "Add devices to Riverside plant" })
  await dialog.getByRole("checkbox", { name: "Select Meter 1" }).click()
  await expect(dialog.getByRole("region", { name: "What changes" })).toContainText("1 device goes to RiversidePlant.")
  // A device of another place joins the same change.
  await dialog.getByRole("button", { name: /^At another place/ }).or(dialog.getByRole("tab", { name: /^At another place/ })).or(dialog.getByRole("radio", { name: /^At another place/ })).click()
  await dialog.getByRole("checkbox", { name: "Select Meter 3" }).click()
  await expect(dialog.getByRole("region", { name: "What changes" })).toContainText("1 device moves to RiversidePlant from where it is now.")
  await page.screenshot({ path: info.outputPath("add-devices.png") })
  expect(asked).toEqual([])
  await dialog.getByRole("button", { name: "Place or move 2 devices" }).click()
  await expect(dialog).toBeHidden()
  expect(asked).toEqual([{ target: plant.uuid, devices: ["device-1", "device-3"] }])
  expect(errors).toEqual([])
})
