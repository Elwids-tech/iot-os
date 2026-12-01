#!/usr/bin/env node
// Opt-in demo: what a digital twin of the simulated building needs from this platform.
// An outside twin reads an organization as an integration application; this script makes
// the organization worth reading. Local stack only, through the public API, safe to rerun.
//
// It does three things, each only where it is not already done:
//   1. Data sources on the OPC UA connection to the building simulator, one for each
//      kind of equipment in the building, with the readings the twin shows for it.
//      Their devices are activated: all 84 at the simulator's `standard` size, all 299
//      at its `tower` size (BMS_SIMULATOR_SIZE=tower), all 193 at its `demo` size. A kind
//      the running size has none of is skipped.
//   2. Three automations that raise the platform's own alerts when a simulator scenario
//      is switched on: a zone too warm, a water leak on a level, a filter alarm. One whose
//      device was reconfigured since is bound to it again and activated.
// A rerun activates devices only on a data source it makes or carries on: equipment of a
// collecting data source that has no device was archived by somebody and stays so.
//   3. An integration application granted exactly those devices, read-only. A grant
//      names at most 100 devices, so a bigger building is granted as a place: one
//      Site, "Example Tower (twin demo)", that every device is placed in. With
//      --token-file its token is issued and written there with the two other settings a
//      client needs. The token is never printed.
//
//
// With --commands (spec 040), two more, each only where it is not already done:
//   4. The command points of seven kinds of equipment, on the data sources step 1 made:
//      blind groups, zone boxes, air handling units, room cooling units, lighting zones,
//      cold stores and grow lights. Each point is added to its device type and marked a
//      command on the map, with the server's limits or states; a mode that takes the
//      equipment out of automatic is an override point, and a state's numbers are
//      labelled with the server's names (a map marked before labels existed is saved
//      again for them). The data source is deployed again and its devices follow. The connection gets the simulator's operator as its
//      write sign-in and its writing switch where it has neither; the deployment's and the
//      organization's switches must already be on (docs/dev/simulators-and-fixtures.md,
//      "Make one point controllable").
//   5. The application is made a partner application, so a person can connect a twin to
//      act for them (ADR-033): its OAuth client, for --redirect-uri. With --partner-file
//      the client id and secret are written there; they are never printed. A client is
//      made once: making another would disconnect everybody who connected the first.
//
// With --garden, the garden floor is run by the platform (the simulator's `demo` size):
//   6. The command points of its planting beds, nutrient station and misting system, as
//      step 4 makes them, and the grow lights' where --commands has not. Each piece of
//      equipment keeps its own control loop: the platform sets a setpoint or a mode, as a
//      supervisor does, and a mode it takes out of automatic is an override.
//   7. Automations that command the floor, each approved by the person signed in: a bed
//      whose line is blocked has its valve closed until somebody releases it (one for
//      each bed, since an automation raises one alert); a
//      light bank that has given the day's light is switched off until the next morning;
//      a leak on the floor closes every bed's valve and stops the misting. Try them with
//      the simulator's `irrigation_blocked` and `water_leak` scenarios
//      (docs/dev/simulators-and-fixtures.md, "The garden floor").
//
// Usage, with the stack up, the bms-simulator service running and its connection
// connected (docs/dev/simulators-and-fixtures.md, "Building management simulator"):
//   node tooling/setup-twin-demo.mjs [--token-file <path>]
//     [--commands [--redirect-uri http://localhost:3000/oauth/callback] [--partner-file <path>]]
//     [--garden [--light-dose 15]]
//     [--api http://127.0.0.1:8001] [--origin http://localhost:5173] [--org acme-manufacturing]
//     [--email shared.operator@example.test] [--password <seed password>]
//     [--connection "Example Tower BMS"] [--application "Twin Studio demo"] [--level L03]
// The organization keeps everything afterwards. Granting again or issuing a token again
// ends the token before it, as the platform always does.
import assert from "node:assert/strict"
import { createRequire } from "node:module"
import { resolve, dirname, join } from "node:path"
import { fileURLToPath } from "node:url"
import { randomUUID } from "node:crypto"
import { existsSync, readFileSync, writeFileSync } from "node:fs"

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..")
const require = createRequire(join(root, "apps/portal/package.json"))
const { request } = require("@playwright/test")
const arg = (name, fallback) => {
  const index = process.argv.indexOf("--" + name)
  return index > 0 ? process.argv[index + 1] : fallback
}
const base = arg("api", "http://127.0.0.1:8001")
const origin = arg("origin", "http://localhost:5173")
const level = arg("level", "L03")
const NS = "urn:example:bms:example-tower"
const ABILITIES = ["devices:read", "telemetry:read", "telemetry:stream", "alerts:read", "entities:read"]
const delay = (ms) => new Promise((r) => setTimeout(r, ms))
const done = (text) => console.log("OK   " + text)

// One kind of equipment: the example the readings are taken from, and the readings a twin
// shows for it (what its card reads first, then its alarm contacts). The other equipment
// of the kind is found by its declared type; zone boxes come in three types that share
// their readings, so they are found by those names. The simulator's `standard` size has
// 84 pieces of equipment in the first 24 kinds; its `tower` size has 299 in the first 53;
// its `demo` size has 193, with the garden floor's and the auditorium's at the end. A kind
// the running simulator has none of is skipped, and a kind with two examples takes the
// first the server has: the kitchen and garden are on Level 1 at one size and on the
// garden floor (L04) at another.
const kind = (name, example, readings, by = "type") => ({ name: `${name} (twin demo)`, type: `${name} (twin demo)`, examples: [example].flat(), readings, by })
const SOURCES = [
  kind("Zone boxes", "L03-VAV-2", ["zone_temperature", "temperature_setpoint", "damper_position", "occupancy"], "names"),
  kind("Air handling units", "L03-AHU-1", ["supply_fan_status", "supply_air_temperature", "supply_fan_fault", "filter_alarm"]),
  kind("Floor sensors", "L03-SEN-1", ["leak_detector", "plant_room_temperature"]),
  kind("Lighting zones", "L03-LTG-1", ["light_level", "power", "lights_on"]),
  kind("Blind groups", "L03-BLD-1", ["position"]),
  kind("Electricity sub-meters", "L03-EM-1", ["power", "energy"]),
  kind("Main electricity meters", "B1-MM-1", ["power", "energy_imported"]),
  kind("Room cooling units", "L02-CRAC-1", ["return_air_temperature", "supply_air_temperature", "fault", "high_temperature_alarm", "leak_alarm"]),
  kind("Uninterruptible supplies", "L02-UPS-1", ["load", "battery_charge", "on_battery_alarm", "low_battery_alarm", "fault"]),
  kind("Server room sensors", "L02-SEN-2", ["room_temperature", "room_humidity", "leak_detector"]),
  kind("Chillers", "L10-CH-1", ["chilled_water_supply_temperature", "load", "power", "status", "fault"]),
  kind("Pumps", "L10-PCHWP-1", ["status", "power", "fault"]),
  kind("Variable pumps", "L10-SCHWP-1", ["speed", "power", "status", "fault"]),
  kind("Chilled water plants", "L10-CHP-1", ["plant_load", "supply_temperature", "return_temperature", "chillers_running"]),
  kind("Boilers", "L10-BLR-1", ["supply_temperature", "firing_rate", "status", "fault"]),
  kind("Heating plants", "L10-HP-1", ["supply_temperature", "return_temperature"]),
  kind("Outdoor air units", "L10-OAU-1", ["supply_air_temperature", "airflow", "fan_status", "fault", "filter_alarm"]),
  kind("Plant floor sensors", "L10-SEN-1", ["plant_room_temperature", "refrigerant_leak_alarm"]),
  kind("Cooling towers", "RF-CT-1", ["leaving_water_temperature", "fan_speed", "vibration_alarm", "low_basin_level_alarm"]),
  kind("Solar inverters", "RF-PV-1", ["output_power", "energy", "fault"]),
  kind("Weather stations", "RF-WX-1", ["outdoor_temperature", "outdoor_humidity", "wind_speed"]),
  kind("Exhaust fans", "RF-EF-1", ["status", "fault"]),
  kind("Stair pressurisation fans", "RF-SPF-1", ["stair_pressure", "status", "fault"]),
  // What the `tower` size adds to the `standard` one: the two basements, the ground floor and Level 1.
  // More floors of kinds the `standard` size already has. Each takes what no source collects yet.
  kind("Zone boxes, other floors", "L04-VAV-2", ["zone_temperature", "temperature_setpoint", "damper_position", "occupancy"], "names"),
  kind("Air handling units, other floors", "L04-AHU-1", ["supply_fan_status", "supply_air_temperature", "supply_fan_fault", "filter_alarm"]),
  kind("Floor sensors, other floors", "L04-SEN-1", ["leak_detector", "plant_room_temperature"]),
  kind("Lighting zones, other floors", "L04-LTG-1", ["light_level", "power", "lights_on"]),
  kind("Blind groups, other floors", "L04-BLD-1", ["position"]),
  kind("Electricity sub-meters, other floors", "L04-EM-1", ["power", "energy"]),
  kind("Pumps, other floors", "B1-BP-1", ["status", "power", "fault"]),
  kind("Tanks", "B1-TNK-1", ["level", "low_level_alarm", "high_level_alarm"]),
  kind("Generators", "B1-GEN-1", ["fuel_level", "output_power", "status", "engine_temperature", "fault", "low_fuel_alarm"]),
  kind("Transformers", "B1-TX-1", ["load", "winding_temperature", "power", "over_temperature_alarm"]),
  kind("Transfer switches", "B1-ATS-1", ["mains_available", "fault"]),
  kind("Water meters", "B1-WM-1", ["flow", "volume", "leak_alarm"]),
  kind("Hot water heaters", "B1-DHW-1", ["tank_temperature", "return_temperature", "pump_status", "fault", "low_temperature_alarm"]),
  kind("Fire systems", "B1-FIRE-1", ["sprinkler_tank_level", "system_normal", "any_fire_alarm", "panel_fault", "sprinkler_flow", "tank_low_alarm"]),
  kind("Vehicle chargers", "B1-EVC-1", ["power", "energy"]),
  kind("Basement 1 sensors", "B1-SEN-1", ["switchroom_temperature", "generator_room_temperature", "water_room_temperature"]),
  kind("Car park ventilation", "B2-CPV-1", ["highest_co"]),
  kind("Car park fans", "B2-CPF-1", ["speed", "power", "status", "fault"]),
  kind("Sump pumps", "B2-SMP-1", ["pit_level", "status", "fault", "high_level_alarm"]),
  kind("Basement 2 sensors", "B2-SEN-1", ["leak_detector"]),
  kind("Lifts", "G-LIFT-1", ["current_level", "load", "fault"]),
  kind("Fan coil units", "G-FCU-1", ["room_temperature", "fan_speed", "valve_position", "fan_status", "fault", "condensate_alarm"]),
  kind("Ground floor sensors", "G-SEN-1", ["leak_detector"]),
  kind("Kitchen exhaust fans", ["L01-KEF-1", "L04-KEF-1"], ["speed", "status", "fault"]),
  kind("Level 1 sensors", ["L01-SEN-1", "L04-SEN-1"], ["kitchen_temperature", "gas_leak_alarm"]),
  kind("Roof sensors", "RF-SEN-1", ["lift_machine_room_temperature"]),
  // Level 1's cold stores and indoor garden (the simulator's tower size, from 2026-11-29).
  kind("Cold rooms", ["L01-CR-1", "L04-CR-1"], ["room_temperature", "product_temperature", "door_open", "compressor_status", "defrost_active", "power", "high_temperature_alarm", "door_open_alarm"]),
  kind("Freezer rooms", ["L01-FR-1", "L04-FR-1"], ["room_temperature", "product_temperature", "door_open", "compressor_status", "defrost_active", "power", "high_temperature_alarm", "door_open_alarm"]),
  kind("Grow lights", ["L01-GL-1", "L04-GL-1"], ["light_level", "daily_light", "power", "lights_on", "uv_on", "uv_lockout"]),
  kind("Garden sensors", ["L01-GDN-1", "L04-GDN-1"], ["air_temperature", "humidity", "co2", "tank_level", "irrigation_pump_status", "low_tank_alarm", "leak_detector"]),
  // The `demo` size's garden floor and auditorium.
  kind("Planting beds", "L04-BED-1", ["soil_moisture", "water_flow", "valve_open", "no_flow_alarm", "dry_alarm"]),
  kind("Nutrient stations", "L04-NUT-1", ["feed_conductivity", "feed_ph", "nutrient_a_level", "nutrient_b_level", "dosing_pump_status", "low_nutrient_alarm", "ph_alarm"]),
  kind("Misting systems", "L04-MST-1", ["humidity", "water_flow", "mist_valve_open"]),
  kind("Auditorium systems", "L01-AUD-1", ["people_count", "event_active", "stage_lighting_power", "av_power"]),
]
// The command points of --commands, by the kind (as SOURCES names it) whose data source
// gains them. `override` marks a mode whose first state, Auto, is the equipment running by
// itself; writing any other state takes it out of automatic for the override's time.
// Setpoints and modes, each with a reading of what it is set to. Zone boxes take only the
// temperature setpoint: the core type has no minimum airflow. A request (enable, an
// occupancy or schedule override) is a momentary act with no such reading, and is left out.
const point = (key, override = false) => ({ key, override })
const BLINDS = [point("position_setpoint"), point("mode", true)]
const ZONES = [point("temperature_setpoint")]
const AIR = [point("supply_air_temperature_setpoint"), point("duct_static_pressure_setpoint"), point("minimum_outdoor_air"), point("mode", true)]
const LIGHTS = [point("level"), point("mode", true)]
const COMMANDS = {
  "Blind groups": BLINDS, "Blind groups, other floors": BLINDS,
  "Zone boxes": ZONES, "Zone boxes, other floors": ZONES,
  "Air handling units": AIR, "Air handling units, other floors": AIR,
  "Room cooling units": [point("temperature_setpoint"), point("humidity_setpoint")],
  "Lighting zones": LIGHTS, "Lighting zones, other floors": LIGHTS,
  "Cold rooms": [point("temperature_setpoint")], "Freezer rooms": [point("temperature_setpoint")],
  "Grow lights": LIGHTS,
}
const commands = process.argv.includes("--commands")
// What --garden adds to them: the rest of the garden floor.
const garden = process.argv.includes("--garden")
const GARDEN_COMMANDS = {
  "Grow lights": LIGHTS,
  "Planting beds": [point("moisture_setpoint"), point("valve_mode", true)],
  "Nutrient stations": [point("conductivity_setpoint"), point("ph_setpoint")],
  "Misting systems": [point("humidity_setpoint"), point("mode", true)],
}
const WANTED = { ...(commands ? COMMANDS : {}), ...(garden ? GARDEN_COMMANDS : {}) }
// The garden's automations (--garden). Each is a set of chains: one reading, compared where
// it is a number, that raises an alert and sets points. A mode is set by its state's place
// in the server's list (Auto, then On or Open, then Off or Closed), and held for `hold`.
const CLOSED = 2
const OFF = 2
const BEDS = [1, 2, 3, 4, 5, 6].map((n) => `L04-BED-${n}`)
const dose = Number(arg("light-dose", "15"))
const GARDEN_AUTOMATIONS = [
  // An automation raises one alert, so each bed has its own.
  ...BEDS.map((bed) => ({
    name: `Twin demo: garden, blocked irrigation line (${bed})`,
    hold: "until_released",
    chains: [{ device: bed, key: "no_flow_alarm", title: `No water reaching ${bed}`, set: [{ device: bed, key: "valve_mode", value: CLOSED }] }],
  })),
  {
    name: "Twin demo: garden, day's light given",
    hold: "next_morning",
    chains: [1, 2, 3, 4, 5, 6].map((n) => `L04-GL-${n}`).map((bank) => ({ device: bank, key: "daily_light", compare: { operator: "gte", value: dose }, set: [{ device: bank, key: "mode", value: OFF }] })),
  },
  {
    name: "Twin demo: garden, leak on the floor",
    hold: "until_released",
    chains: [{ device: "L04-GDN-1", key: "leak_detector", title: "Leak on the garden floor", set: [...BEDS.map((bed) => ({ device: bed, key: "valve_mode", value: CLOSED })), { device: "L04-MST-1", key: "mode", value: OFF }] }],
  },
]
// One automation: a reading of one device, compared where it is a number, raising an alert.
const AUTOMATIONS = [
  { name: `Twin demo: zone too warm (${level}-VAV-2)`, device: `${level}-VAV-2`, key: "zone_temperature", compare: { operator: "gt", value: 25 }, title: "Zone too warm" },
  { name: `Twin demo: water leak (${level})`, device: `${level}-SEN-1`, key: "leak_detector", title: `Water leak on ${level}` },
  { name: `Twin demo: filter alarm (${level}-AHU-1)`, device: `${level}-AHU-1`, key: "filter_alarm", title: "Air handling unit filter alarm" },
]

const context = await request.newContext({ baseURL: base, extraHTTPHeaders: { Accept: "application/json", Origin: origin, Referer: origin + "/" } })
await context.get("/sanctum/csrf-cookie")
async function api(method, path, data, expected) {
  let response
  // The API limits how often a person may deploy or browse; a refusal for that says how long to wait.
  for (let attempt = 0; ; attempt += 1) {
    const cookie = (await context.storageState()).cookies.find((c) => c.name === "XSRF-TOKEN")
    response = await context.fetch(path, { method, data, headers: cookie ? { "X-XSRF-TOKEN": decodeURIComponent(cookie.value) } : {} })
    if (response.status() !== 429 || attempt >= 8) break
    await delay((Number(response.headers()["retry-after"]) || 30) * 1000 + 1000)
  }
  const body = await response.json().catch(() => ({}))
  // A refusal is shown by its message only: a body can carry a token.
  const said = typeof body.message === "string" ? body.message : JSON.stringify(body.errors ?? {}).slice(0, 400)
  if (expected) assert.equal(response.status(), expected, `${method} ${path}: ${said}`)
  else assert.ok(response.ok(), `${method} ${path}: ${response.status()} ${said}`)
  return body
}
async function until(name, action, predicate, seconds = 90) {
  const deadline = Date.now() + seconds * 1000
  let result
  while (Date.now() < deadline) {
    result = await action()
    if (predicate(result)) return result
    await delay(1500)
  }
  throw new Error(`${name} did not happen in ${seconds} s`)
}

// An organization administrator: the seeded platform accounts must set up two-step sign-in first.
const user = (await api("POST", "/api/v1/auth/login", { email: arg("email", "shared.operator@example.test"), password: arg("password", process.env.SEED_PASSWORD || "password") })).data
const organization = user.organizations.find((o) => o.slug === arg("org", "acme-manufacturing"))
assert.ok(organization, "The account is not in that organization")
const path = `/api/v1/organizations/${organization.uuid}`
const connection = (await api("GET", `${path}/adapter-connections`)).data.find((c) => c.name === arg("connection", "Example Tower BMS"))
assert.ok(connection, "Create the OPC UA connection to the simulator first (docs/dev/simulators-and-fixtures.md)")
const conn = `${path}/adapter-connections/${connection.uuid}`
assert.equal((await api("POST", `${conn}/test`)).data.connected, true, "The connection does not connect")

// 1. Data sources. One that already collects the same readings from the same equipment
// is used as it is, whatever it is called, so a device is never collected twice.
const devices = {}
// Each collected device's kind and name, by its id: a place names every reading of every device in it.
const kinds = {}
// The data sources of the kinds --commands makes controllable.
const controllable = []
// The running sources and their maps, read once and again only after this run starts one:
// with fifty kinds, reading every source for every kind would be thousands of requests.
let running = null
const runningSources = async () => {
  if (!running) {
    running = []
    for (const candidate of (await api("GET", `${path}/device-adapters`)).data.filter((a) => a.status === "running")) {
      running.push({ candidate, map: (await api("GET", `${path}/device-adapters/${candidate.uuid}`)).data.source?.point_map })
    }
  }
  return running
}
for (const spec of SOURCES) {
  const collecting = []
  // Every piece of equipment a running source already collects, whatever its kind: a
  // source made here for more floors of a kind leaves those to the source that has them.
  const collected = new Set()
  for (const { candidate, map } of await runningSources()) {
    if (map?.protocol !== "opcua") continue
    for (const e of map.equipment ?? []) collected.add(e.display_name)
    if (!map.equipment?.some((e) => spec.examples.includes(e.display_name))) continue
    if (spec.readings.every((key) => map.readings.some((r) => r.address?.relative_path?.at(-1)?.name === key))) collecting.push(candidate)
  }
  // Where two do, the choice must not change between runs, or the grant would: the one
  // this script named, else the oldest.
  collecting.sort((a, b) => (a.name === spec.name ? 0 : 1) - (b.name === spec.name ? 0 : 1) || String(a.created_at ?? "").localeCompare(String(b.created_at ?? "")) || a.name.localeCompare(b.name))
  let adapter = collecting[0]
  let expected = 1
  // One this script saved on an earlier run that stopped before it was collecting: carry on with it.
  let started = adapter ? null : (await api("GET", `${path}/device-adapters`)).data.find((a) => a.name === spec.name)
  if (started) {
    const saved = (await api("GET", `${path}/device-adapters/${started.uuid}`)).data
    expected = saved.source?.point_map?.equipment?.length ?? 1
    const review = saved.status === "running" ? null : (await api("POST", `${path}/device-adapters/${saved.uuid}/test`, { draft_revision: saved.draft_revision })).data
    if (review && !review.valid) {
      // A draft that cannot pass its review was never collecting: it is made again from the server.
      await api("DELETE", `${path}/device-adapters/${saved.uuid}`)
      started = null
    } else if (review) {
      await api("POST", `${path}/device-adapters/${saved.uuid}/deploy`, { request_uuid: randomUUID(), draft_revision: saved.draft_revision }, 202)
      await until(`${spec.name} collecting`, () => api("GET", `${path}/device-adapters/${saved.uuid}`), (r) => r.data.status === "running" || r.data.status === "failed", 300).then((r) => assert.equal(r.data.status, "running", "The data source failed to start"))
    }
    if (started) adapter = saved
  }
  if (!adapter) {
    // The first example the server has, of this kind: one size's garden floor has a
    // set of sensors under a key that is a floor's own sensors at another size.
    let box = null
    let points = []
    for (const example of spec.examples) {
      const found = (await api("POST", `${conn}/nodes/search`, { text: example })).data.matches.find((n) => n.display_name === example && n.kind !== "point")
      if (!found) continue
      const children = (await api("GET", `${conn}/nodes?parent=${encodeURIComponent(`nsu=${found.namespace_uri};${found.node_id}`)}`)).data.items
      const read = spec.readings.map((key) => children.find((n) => n.name === key)).filter(Boolean)
      if (read.length !== spec.readings.length) continue
      box = found
      points = read
      break
    }
    // The running size has no such equipment: nothing to collect.
    if (!box) {
      console.log(`     ${spec.name}: the server has no ${spec.examples.join(" or ")} with these readings; skipped`)
      continue
    }
    const suggested = (await api("POST", `${conn}/point-map/suggest`, { points: points.map((p) => ({ node: `nsu=${p.namespace_uri};${p.node_id}`, name: p.name, display_name: p.display_name })) })).data
    assert.equal(suggested.refused.length, 0, "A reading cannot be stored: " + suggested.refused.map((r) => r.node).join(", "))
    // A number the server gives no unit for is a count (chillers running, starts): the platform wants one named.
    const readings = suggested.readings.map((r, i) => ({ ...r, unit: r.data_type === "number" ? r.unit || "count" : (r.unit ?? null), scale: 1, offset: 0, address: { relative_path: [{ namespace_uri: NS, name: points[i].name }] } }))
    const first = { source_id: box.path.map((s) => s.name).join("/"), display_name: box.display_name, address: { node_id: box.node_id, namespace_uri: box.namespace_uri, path: box.path } }
    const similar = (await api("POST", `${conn}/nodes/similar`, { equipment: { node: `nsu=${box.namespace_uri};${box.node_id}`, path: box.path }, points: readings.map((r) => ({ key: r.key, name: r.address.relative_path[0].name })), by: spec.by })).data
    const others = similar.matches
      .filter((m) => m.source_id !== first.source_id && !m.missing?.length && !collected.has(m.display_name))
      .map((m) => ({ source_id: m.source_id, display_name: m.display_name, address: { ...m.address, namespace_uri: m.address.namespace_uri ?? NS, path: m.address.path.map((s) => ({ ...s, namespace_uri: s.namespace_uri ?? NS })) } }))
    const equipment = [first, ...others]
    expected = equipment.length
    const typed = { readings: readings.map((r) => ({ key: r.key, name: r.name, data_type: r.data_type, unit: r.unit ?? null })) }
    // A device type of this name can be left by a run that stopped; the next one is told apart.
    const type = await api("POST", `${path}/device-adapters/point-map/device-type`, { name: spec.type, ...typed }).then((r) => r.data).catch(async () => (await api("POST", `${path}/device-adapters/point-map/device-type`, { name: `${spec.type} ${randomUUID().slice(0, 4)}`, ...typed })).data)
    const saved = (await api("POST", `${path}/device-adapters`, { request_uuid: randomUUID(), name: spec.name, artifact_uuid: type.artifact_uuid, source: { type: "opcua", connection_uuid: connection.uuid, point_map: { version: 1, protocol: "opcua", rhythm_seconds: 300, readings, equipment } } }, 201)).data
    const review = (await api("POST", `${path}/device-adapters/${saved.uuid}/test`, { draft_revision: saved.draft_revision })).data
    assert.equal(review.valid, true, "The review found problems: " + JSON.stringify(review.problems).slice(0, 400))
    await api("POST", `${path}/device-adapters/${saved.uuid}/deploy`, { request_uuid: randomUUID(), draft_revision: saved.draft_revision }, 202)
    await until(`${spec.name} collecting`, () => api("GET", `${path}/device-adapters/${saved.uuid}`), (r) => r.data.status === "running" || r.data.status === "failed", 300).then((r) => assert.equal(r.data.status, "running", "The data source failed to start"))
    adapter = saved
    running = null
  }
  const candidates = `${path}/device-adapters/${adapter.uuid}/candidates`
  const sources = await until(`${spec.name} reporting`, () => api("GET", candidates), (r) => r.data.length >= expected, 150)
  // A device is activated once it has reported every reading of its kind. A reading
  // that has not changed since the source started arrives with the next full report
  // (the map's rhythm, five minutes), so a refusal is tried again until then.
  const deadline = Date.now() + 8 * 60 * 1000
  // Only a data source this run made or carried on is activated: on one that was already
  // collecting, equipment without a device is equipment somebody archived, and a rerun
  // must not bring it back as a new device.
  for (; !collecting[0];) {
    const waiting = (await api("GET", candidates)).data.filter((c) => !c.device && !c.in_use_in)
    if (!waiting.length) break
    const activation = (await api("POST", `${candidates}/activate`, { sources: waiting.map((c) => ({ candidate_uuid: c.uuid })) }, 202)).data
    const batch = await until(`${spec.name} activating`, () => api("GET", `${candidates}/activations/${activation.uuid}`), (r) => r.data.status === "done" || r.data.status === "failed", 200)
    const failures = batch.data.results.filter((r) => r.outcome === "failed")
    if (!failures.length) break
    assert.ok(Date.now() < deadline, `${failures.length} devices of ${spec.name} could not be activated: ${failures[0].message ?? "no reason given"}`)
    console.log(`     ${spec.name}: ${failures.length} not ready yet (${String(failures[0].message ?? "").slice(0, 120)}); trying again`)
    await delay(45000)
  }
  const active = (await api("GET", candidates)).data.filter((c) => c.device)
  for (const c of active) {
    devices[c.name ?? c.device.name] = c.device.uuid
    kinds[c.device.uuid] = { kind: spec.name, name: c.name ?? c.device.name }
  }
  done(`${collecting[0] ? "collecting already" : started ? "carried on" : "created"}: ${adapter.name ?? spec.name}, ${active.length} devices, readings ${spec.readings.join(", ")}`)
  const base = spec.name.replace(/ \(twin demo\)$/, "")
  if (WANTED[base]) controllable.push({ kind: base, adapter: adapter.uuid })
}

// 4 and 6. Command points (--commands, --garden): added to their kinds' data sources, then deployed.
if (commands || garden) {
  const writing = async () => (await api("GET", `${path}/adapter-connections`)).data.find((c) => c.uuid === connection.uuid)?.write ?? {}
  let write = await writing()
  // The connection's own part: the simulator's operator as its write sign-in, and its switch.
  // The deployment's and the organization's switches are the platform's to turn.
  if (!write.switches?.sign_in) {
    const secrets = join(root, ".local/devices/bms-simulator.json")
    assert.ok(existsSync(secrets), `No write sign-in, and the simulator's sign-in file ${secrets} is not there`)
    const { username, password } = JSON.parse(readFileSync(secrets, "utf8")).operator
    await api("PUT", `${conn}/write-sign-in`, { identity: "username", username, password })
    done("write sign-in: the simulator's operator")
    write = await writing()
  }
  if (write.switches?.sign_in && !write.switches?.connection) {
    await api("PUT", `${conn}/writing`, { enabled: true })
    done("writing turned on for the connection")
    write = await writing()
  }
  assert.ok(write.allowed, `The connection does not write: ${write.message ?? write.reason} (docs/dev/simulators-and-fixtures.md, "Make one point controllable")`)
  for (const { kind: name, adapter: uuid } of controllable) await controllablePoints(name, uuid)
}

/** Adds a kind's command points to its data source and its device type, and deploys it again. */
async function controllablePoints(name, uuid) {
  const wanted = WANTED[name]
  const adapterPath = `${path}/device-adapters/${uuid}`
  let adapter = (await api("GET", adapterPath)).data
  let map = adapter.source.point_map
  const has = (key) => map.readings.find((r) => r.address?.relative_path?.at(-1)?.name === key)
  // A state's numbers are labelled with the server's names (Auto, Manual) when the map is
  // saved: a device type made before that has none, and saving the same map again labels them.
  const labelled = (reading) => {
    const states = adapter.profile.parameters.find((p) => p.key === reading.key)?.display?.states ?? []
    return reading.command.states.every((value) => states.some((state) => state.value === value))
  }
  const unlabelled = map.readings.filter((r) => r.command?.states && !labelled(r))
  if (wanted.every((p) => has(p.key)?.command) && !unlabelled.length) {
    done(`commands already: ${adapter.name}, ${wanted.map((p) => p.key).join(", ")}`)
    return
  }
  // The new readings, as the server describes them on the map's first equipment.
  const first = map.equipment[0]
  const children = (await api("GET", `${conn}/nodes?parent=${encodeURIComponent(`nsu=${first.address.namespace_uri};${first.address.node_id}`)}`)).data.items
  const missing = wanted.filter((p) => !has(p.key)).map((p) => {
    const node = children.find((n) => n.name === p.key)
    assert.ok(node, `${first.display_name} has no ${p.key}`)
    return node
  })
  if (missing.length) {
    const suggested = (await api("POST", `${conn}/point-map/suggest`, { points: missing.map((n) => ({ node: `nsu=${n.namespace_uri};${n.node_id}`, name: n.name, display_name: n.display_name })) })).data
    assert.equal(suggested.refused.length, 0, "A command point cannot be stored: " + suggested.refused.map((r) => r.node).join(", "))
    map = { ...map, readings: [...map.readings, ...suggested.readings.map((r, i) => ({ ...r, scale: 1, offset: 0, address: { relative_path: [{ namespace_uri: NS, name: missing[i].name }] } }))] }
  }
  // What the server lets be written, with its limits or states.
  const offered = (await api("POST", `${conn}/point-map/command-points`, { point_map: map })).data.command_points
  map = {
    ...map,
    readings: map.readings.map((reading) => {
      const want = wanted.find((p) => p.key === reading.address?.relative_path?.at(-1)?.name)
      if (!want || reading.command) return reading
      const server = offered[reading.key]
      assert.ok(server?.writable !== false, `${first.display_name} does not let ${want.key} be written`)
      const command = { state_key: reading.key }
      if (server?.states?.length) {
        command.states = server.states.map((_, index) => index)
        if (want.override) command.override = { automatic: Math.max(0, server.states.indexOf("Auto")) }
      } else {
        command.limits = server?.limits ?? reading.range
        assert.ok(command.limits, `${want.key} has no limits`)
      }
      // A command point is written as it is: no scale or offset.
      const { scale: _scale, offset: _offset, ...plain } = reading
      return { ...plain, command }
    }),
  }
  // The device type gains the new readings first: the data source must run on a revision that has them.
  const profileUuid = adapter.profile.profile.uuid
  const profilePath = `${path}/device-profiles/${profileUuid}`
  const known = new Set(adapter.profile.parameters.map((p) => p.key))
  let artifact = adapter.artifact_uuid
  const added = map.readings.filter((r) => !known.has(r.key))
  if (added.length) {
    let profile = (await api("GET", profilePath)).data
    for (const reading of added) {
      const [kind, type] = reading.data_type === "number" ? ["measurement", "number"] : reading.data_type === "boolean" ? ["state", "boolean"] : ["state", "integer"]
      const created = await api("POST", `${profilePath}/parameters`, { draft_revision: profile.draft_revision, key: reading.key, label: reading.name, kind, data_type: type, unit: type === "number" ? (reading.unit ?? null) : null, reports_state: true, accepts_command: false }, 201)
      profile = (await api("GET", profilePath)).data
      assert.ok(created.data?.uuid, `${reading.key} was not added to the device type`)
    }
    artifact = (await api("POST", `${profilePath}/publish`, { draft_revision: profile.draft_revision }, 201)).data.uuid
  }
  // Saving the map publishes the revision whose new parameters accept commands, and the
  // deployment carries every device of the data source to it.
  adapter = (await api("PUT", adapterPath, { draft_revision: adapter.draft_revision, name: adapter.name, artifact_uuid: artifact, source: { ...adapter.source, point_map: map } })).data
  const review = (await api("POST", `${adapterPath}/test`, { draft_revision: adapter.draft_revision })).data
  assert.equal(review.valid, true, `${adapter.name}: the review found problems: ` + JSON.stringify(review.problems).slice(0, 400))
  await api("POST", `${adapterPath}/deploy`, { request_uuid: randomUUID(), draft_revision: adapter.draft_revision }, 202)
  await until(`${adapter.name} deployed`, () => api("GET", adapterPath), (r) => r.data.status === "running" && r.data.applied_revision_uuid === r.data.desired_revision_uuid || r.data.status === "failed", 300)
    .then((r) => assert.equal(r.data.status, "running", `${adapter.name} failed to deploy`))
  // Its devices follow when the adapter's new birth names the points, a minute or so on:
  // wait for one, so the automations are bound again after they moved, not before.
  const one = (await api("GET", `${adapterPath}/candidates`)).data.find((c) => c.device)?.device.uuid
  if (one) {
    const commanding = async () => {
      const device = (await api("GET", `${path}/devices/${one}`)).data
      const applied = device.configurations?.find((c) => c.uuid === device.applied_configuration_uuid)
      return new Set((applied?.definition?.mappings ?? []).filter((m) => m.command_metric).map((m) => m.metric))
    }
    await until(`${adapter.name}'s devices following`, commanding, (keys) => wanted.every((p) => keys.has(p.key)), 240)
  }
  done(`commands: ${adapter.name}, ${wanted.map((p) => p.key).join(", ")}`)
}

/**
 * An automation whose device was reconfigured (step 4 deploys a data source again, and its
 * devices move to a new configuration) is suspended with `binding_changed`: each binding
 * is pointed at the device's applied configuration and generation, and it is activated
 * again. One that still holds is left as it is.
 */
async function rebind(listed, hold = null) {
  const current = (await api("GET", `${path}/workflows/${listed.uuid}`)).data
  if (current.deployment_status === "inactive") return false
  let changed = false
  const bindings = []
  for (const binding of current.workflow.bindings) {
    const device = (await api("GET", `${path}/devices/${binding.device_uuid}`)).data
    const fresh = device.applied_configuration_uuid !== binding.configuration_uuid || device.deployment_generation !== binding.generation
    changed ||= fresh
    bindings.push(fresh ? { ...binding, configuration_uuid: device.applied_configuration_uuid, generation: device.deployment_generation } : binding)
  }
  if (!changed) return false
  const saved = (await api("PUT", `${path}/workflows/${current.uuid}`, { draft_revision: current.draft_revision, name: current.name, workflow: { ...current.workflow, bindings } })).data
  await api("POST", `${path}/workflows/${current.uuid}/deployments`, { operation_uuid: randomUUID(), draft_revision: saved.draft_revision, expected_generation: current.deployment_generation, target_state: "active", command_grants: grants(current.workflow, hold) }, 202)
  const applied = await until(`${current.name} applied`, () => api("GET", `${path}/workflows/${current.uuid}`), (r) => ["applied", "failed", "suspended"].includes(r.data.deployment_status) && r.data.pending_operation_uuid === null, 120)
  assert.equal(applied.data.deployment_status, "applied", `${current.name} did not activate again: ${applied.data.deployment_diagnostic ?? applied.data.deployment_status}`)
  return true
}

/**
 * One grant for each setting an automation makes, as its reviewer approves them: the
 * value the step names and no other, at most once a minute, with no end date. A mode
 * that takes equipment out of automatic is held for `hold`.
 */
function grants(workflow, hold) {
  return workflow.nodes.filter((n) => n.type === "action.command.v1").map((n) => ({ node_id: n.id, binding: n.config.binding, value: n.config.value, cooldown_seconds: n.config.cooldown_seconds, max_per_minute: 1, ...(hold ? { override_duration: hold } : {}) }))
}

// 2. Automations.
const settings = (await api("GET", `${path}/workflows/dag/settings`)).data
if (!settings.enabled || settings.stopped) await api("PUT", `${path}/workflows/dag/settings`, { revision: settings.revision, enabled: true, stopped: false })
const workflows = (await api("GET", `${path}/workflows?kind=all&search=${encodeURIComponent("Twin demo")}`)).data
for (const spec of AUTOMATIONS) {
  const existing = workflows.find((w) => w.name === spec.name && !w.archived_at)
  if (existing) {
    done(`automation ${await rebind(existing) ? "bound again to its device's new configuration" : "already there"}: ${spec.name}`)
    continue
  }
  const uuid = devices[spec.device]
  assert.ok(uuid, `${spec.device} is not collected`)
  const device = (await api("GET", `${path}/devices/${uuid}`)).data
  const reading = await until(`${spec.device} reporting ${spec.key}`, () => api("GET", `${path}/devices/${uuid}/measurements/latest`), (r) => r.data.some((m) => m.key === spec.key), 120).then((r) => r.data.find((m) => m.key === spec.key))
  const workflow = {
    schema_version: "automation-workflow.v2",
    uuid: randomUUID(),
    version_uuid: randomUUID(),
    organization_uuid: organization.uuid,
    bindings: [{ role: "reading", device_uuid: uuid, configuration_uuid: device.applied_configuration_uuid, generation: device.deployment_generation, parameter_uuid: reading.parameter_uuid, data_type: reading.data_type, unit: reading.unit ?? "", fresh_seconds: 900 }],
    nodes: [
      { id: "reading", type: "source.parameter.v1", config: { binding: "reading" } },
      ...(spec.compare ? [{ id: "over", type: "compare.v1", config: spec.compare }] : []),
      { id: "alert", type: "action.alert.v1", config: { title: spec.title } },
    ],
    edges: spec.compare
      ? [{ source: "reading", source_port: "out", target: "over", target_port: "in" }, { source: "over", source_port: "out", target: "alert", target_port: "in" }]
      : [{ source: "reading", source_port: "out", target: "alert", target_port: "in" }],
  }
  const validation = await api("POST", `${path}/workflows/dag/validate`, { workflow })
  assert.equal(validation.valid, true, `${spec.name} is not valid: ${JSON.stringify(validation).slice(0, 400)}`)
  const saved = (await api("POST", `${path}/workflows`, { name: spec.name, workflow }, 201)).data
  await api("POST", `${path}/workflows/${saved.uuid}/deployments`, { operation_uuid: randomUUID(), draft_revision: saved.draft_revision, expected_generation: 0, target_state: "active", command_grants: [] }, 202)
  const applied = await until(`${spec.name} applied`, () => api("GET", `${path}/workflows/${saved.uuid}`), (r) => ["applied", "failed"].includes(r.data.deployment_status), 120)
  assert.equal(applied.data.deployment_status, "applied", `${spec.name} failed to deploy`)
  done(`automation applied: ${spec.name}`)
}

// 7. The garden's automations (--garden): they command, so each setting is granted.
if (garden) {
  for (const spec of GARDEN_AUTOMATIONS) {
    const existing = workflows.find((w) => w.name === spec.name && !w.archived_at)
    if (existing) {
      done(`automation ${await rebind(existing, spec.hold) ? "bound again to its devices' new configuration" : "already there"}: ${spec.name}`)
      continue
    }
    const bindings = []
    // One binding for each point read or set, whichever chains use it.
    const bind = async (name, key) => {
      const role = `${name}.${key}`.toLowerCase().replace(/[^a-z0-9]+/g, "_")
      if (bindings.some((b) => b.role === role)) return role
      const uuid = devices[name]
      assert.ok(uuid, `${name} is not collected: the garden floor is in the simulator's demo size`)
      const device = (await api("GET", `${path}/devices/${uuid}`)).data
      const reading = await until(`${name} reporting ${key}`, () => api("GET", `${path}/devices/${uuid}/measurements/latest`), (r) => r.data.some((m) => m.key === key), 400).then((r) => r.data.find((m) => m.key === key))
      bindings.push({ role, device_uuid: uuid, configuration_uuid: device.applied_configuration_uuid, generation: device.deployment_generation, parameter_uuid: reading.parameter_uuid, data_type: reading.data_type === "integer" ? "number" : reading.data_type, unit: reading.unit ?? "", fresh_seconds: 900 })
      return role
    }
    const nodes = []
    const edges = []
    const edge = (source, target) => edges.push({ source, source_port: "out", target, target_port: "in" })
    for (const [index, chain] of spec.chains.entries()) {
      const id = (part) => `${part}_${index + 1}`
      nodes.push({ id: id("reading"), type: "source.parameter.v1", config: { binding: await bind(chain.device, chain.key) } })
      let from = id("reading")
      if (chain.compare) {
        nodes.push({ id: id("reached"), type: "compare.v1", config: chain.compare })
        edge(from, id("reached"))
        from = id("reached")
      }
      if (chain.title) {
        nodes.push({ id: id("alert"), type: "action.alert.v1", config: { title: chain.title } })
        edge(from, id("alert"))
      }
      // An action fires when its condition turns true, not while it stays so. The cooldown is
      // short so that a fault cleared and tripped again a minute later is acted on again.
      for (const [n, set] of chain.set.entries()) {
        nodes.push({ id: `set_${index + 1}_${n + 1}`, type: "action.command.v1", config: { binding: await bind(set.device, set.key), value: set.value, cooldown_seconds: 60, ttl_seconds: 60 } })
        edge(from, `set_${index + 1}_${n + 1}`)
      }
    }
    const workflow = { schema_version: "automation-workflow.v2", uuid: randomUUID(), version_uuid: randomUUID(), organization_uuid: organization.uuid, bindings, nodes, edges }
    const validation = await api("POST", `${path}/workflows/dag/validate`, { workflow })
    assert.equal(validation.valid, true, `${spec.name} is not valid: ${JSON.stringify(validation).slice(0, 400)}`)
    const saved = (await api("POST", `${path}/workflows`, { name: spec.name, workflow }, 201)).data
    await api("POST", `${path}/workflows/${saved.uuid}/deployments`, { operation_uuid: randomUUID(), draft_revision: saved.draft_revision, expected_generation: 0, target_state: "active", command_grants: grants(workflow, spec.hold) }, 202)
    const applied = await until(`${spec.name} applied`, () => api("GET", `${path}/workflows/${saved.uuid}`), (r) => ["applied", "failed"].includes(r.data.deployment_status), 120)
    assert.equal(applied.data.deployment_status, "applied", `${spec.name} failed to deploy`)
    done(`automation applied: ${spec.name}, ${grants(workflow, spec.hold).length} settings approved`)
  }
}

// 3. The application: exactly these devices, read-only. A grant names up to 100 devices;
// a bigger building is granted as a place instead: one Site that every device stands in.
const granted = Object.values(devices).sort()
let grant = { device_uuids: granted }
if (granted.length > 100) {
  const PLACE = "Example Tower (twin demo)"
  let place = (await api("GET", `${path}/entities`)).data.find((e) => e.name === PLACE)
  if (!place) place = (await api("POST", `${path}/entities`, { type_key: "site", name: PLACE, timezone: "UTC" }, 201)).data
  // Two zone boxes in one place both have a `zone_temperature`: each reading is named
  // after its device there.
  const parameters = (value) => {
    if (Array.isArray(value)) return value.length && value.every((p) => p && typeof p.uuid === "string" && typeof p.key === "string") ? value : value.map(parameters).find(Boolean)
    return value && typeof value === "object" ? Object.values(value).map(parameters).find(Boolean) : undefined
  }
  const here = new Set()
  for (let page = 1; ; page += 1) {
    const list = await api("GET", `${path}/entities/${place.uuid}/devices?page=${page}`)
    for (const d of list.data ?? []) here.add(d.uuid ?? d.device?.uuid)
    if (!list.data?.length || page >= (list.meta?.last_page ?? 1)) break
  }
  let placed = 0
  for (const uuid of granted) {
    if (here.has(uuid)) continue
    // Read for each device: two devices of one kind can be of two device types, whose points differ.
    const { name: device } = kinds[uuid]
    const own = parameters((await api("GET", `${path}/devices/${uuid}`)).data) ?? []
    const leaf_names = Object.fromEntries(own.map((p) => [p.uuid, `${device}.${p.key}`]))
    await api("PUT", `${path}/devices/${uuid}/placement`, { entity_uuid: place.uuid, leaf_names })
    placed += 1
  }
  done(`place: ${PLACE}, ${granted.length} devices in it (${placed} placed now)`)
  grant = { entity_uuids: [place.uuid] }
}
const sameGrant = (a) => JSON.stringify([...(a.device_uuids ?? [])].sort()) === JSON.stringify(grant.device_uuids ?? []) && JSON.stringify([...(a.entity_uuids ?? [])].sort()) === JSON.stringify(grant.entity_uuids ?? [])
const name = arg("application", "Twin Studio demo")
let application = (await api("GET", `${path}/applications`)).data.find((a) => a.name === name && !a.revoked_at)
if (!application) {
  application = (await api("POST", `${path}/applications`, { name, abilities: ABILITIES, ...grant }, 201)).data
  done(`application created: ${name}, ${granted.length} devices`)
} else if (!sameGrant(application) || JSON.stringify([...application.abilities].sort()) !== JSON.stringify([...ABILITIES].sort())) {
  // Changing a grant ends the application's token, so it is changed only when it differs.
  application = (await api("PUT", `${path}/applications/${application.uuid}`, { revision: application.revision, name, abilities: ABILITIES, ...grant })).data
  done(`application granted again: ${name}, ${granted.length} devices (its earlier token no longer works)`)
} else {
  done(`application already granted: ${name}, ${granted.length} devices`)
}
// 5. A partner application (--commands): a person connects the twin to act for them.
if (commands) {
  const access = (await api("GET", `${path}/agent-access`)).data
  assert.ok(access.partner_connections?.available, "This deployment does not offer partner applications: set IOT_PARTNER_CONNECTIONS_ENABLED=true")
  if (!access.partner_connections.enabled) {
    await api("PUT", `${path}/agent-access`, { partner_connections_enabled: true })
    done("partner applications switched on for the organization")
  }
  const current = (await api("GET", `${path}/applications`)).data.find((a) => a.uuid === application.uuid)
  if (current.partner) {
    application = current
    done(`partner application already: ${name} (its client is kept; making another would disconnect everybody)`)
  } else if (!arg("partner-file", null)) {
    // The secret is shown once: without a file to keep it in, the client is not made.
    console.log("     No partner client made: pass --partner-file <path> to make one and keep its secret there.")
  } else {
    const made = (await api("POST", `${path}/applications/${application.uuid}/partner-client`, { revision: current.revision, redirect_uris: [arg("redirect-uri", "http://localhost:3000/oauth/callback")] }, 201)).data
    application = { ...current, revision: made.revision }
    const partnerFile = arg("partner-file", null)
    writeFileSync(partnerFile, `IOT_API_ORIGIN=${base}\nIOT_ORGANIZATION=${organization.uuid}\nIOT_PARTNER_CLIENT_ID=${made.client_id}\nIOT_PARTNER_CLIENT_SECRET=${made.client_secret}\nIOT_PARTNER_REDIRECT_URI=${made.redirect_uris[0]}\n`, { mode: 0o600 })
    done(`partner application: ${name}, its client written to ${partnerFile}`)
  }
}
const tokenFile = arg("token-file", null)
if (tokenFile) {
  const issued = (await api("POST", `${path}/applications/${application.uuid}/token`, { revision: application.revision, abilities: ABILITIES, expires_in_days: 30 }, 201)).data
  // What a client of the integration API reads from its environment; owner-only, never echoed.
  writeFileSync(tokenFile, `IOT_API_ORIGIN=${base}\nIOT_ORGANIZATION=${organization.uuid}\nIOT_APPLICATION_TOKEN=${issued.token}\n`, { mode: 0o600 })
  done(`token issued until ${issued.expires_at} and written to ${tokenFile}`)
} else {
  console.log("     No token issued: pass --token-file <path> to issue one and write the client's settings there.")
}
console.log(`Ready: ${granted.length} devices (${Object.keys(devices).sort().join(" ")}).`)
await context.dispose()
