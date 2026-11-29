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
//      is switched on: a zone too warm, a water leak on a level, a filter alarm.
//   3. An integration application granted exactly those devices, read-only. A grant
//      names at most 100 devices, so a bigger building is granted as a place: one
//      Site, "Example Tower (twin demo)", that every device is placed in. With
//      --token-file its token is issued and written there with the two other settings a
//      client needs. The token is never printed.
//
// Usage, with the stack up, the bms-simulator service running and its connection
// connected (docs/dev/simulators-and-fixtures.md, "Building management simulator"):
//   node tooling/setup-twin-demo.mjs [--token-file <path>]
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
import { writeFileSync } from "node:fs"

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
// Whether the server still has this equipment with these readings. A source left from
// another size of the building names equipment that is gone, or that is something else
// now (a floor's sensors where the kitchen's are): such a source collects nothing of the kind.
const stillThere = async (equipment, readings) => {
  const node = `nsu=${equipment.address.namespace_uri ?? NS};${equipment.address.node_id}`
  const children = await api("GET", `${conn}/nodes?parent=${encodeURIComponent(node)}`).then((r) => r.data.items, () => [])
  return readings.every((key) => children.some((n) => n.name === key))
}
for (const spec of SOURCES) {
  const collecting = []
  // Every piece of equipment a running source already collects, whatever its kind: a
  // source made here for more floors of a kind leaves those to the source that has them.
  const collected = new Set()
  for (const { candidate, map } of await runningSources()) {
    if (map?.protocol !== "opcua") continue
    for (const e of map.equipment ?? []) collected.add(e.display_name)
    const example = map.equipment?.find((e) => spec.examples.includes(e.display_name))
    if (!example) continue
    if (spec.readings.every((key) => map.readings.some((r) => r.address?.relative_path?.at(-1)?.name === key)) && (await stillThere(example, spec.readings))) collecting.push(candidate)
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
  // Only what the source's map names now. A source keeps listing equipment that was taken
  // out of its map (its device archived when the building changed size); that stays as it is.
  const mapped = new Set(((await api("GET", `${path}/device-adapters/${adapter.uuid}`)).data.source?.point_map?.equipment ?? []).map((e) => e.source_id))
  for (;;) {
    const waiting = (await api("GET", candidates)).data.filter((c) => !c.device && !c.in_use_in && mapped.has(c.source_device_id))
    if (!waiting.length) break
    const activation = (await api("POST", `${candidates}/activate`, { sources: waiting.map((c) => ({ candidate_uuid: c.uuid })) }, 202)).data
    const batch = await until(`${spec.name} activating`, () => api("GET", `${candidates}/activations/${activation.uuid}`), (r) => r.data.status === "done" || r.data.status === "failed", 200)
    const failures = batch.data.results.filter((r) => r.outcome === "failed")
    if (!failures.length) break
    assert.ok(Date.now() < deadline, `${failures.length} devices of ${spec.name} could not be activated: ${failures[0].message ?? "no reason given"}`)
    console.log(`     ${spec.name}: ${failures.length} not ready yet (${String(failures[0].message ?? "").slice(0, 120)}); trying again`)
    await delay(45000)
  }
  // An archived device stays listed with the equipment it was: it is no part of the building now.
  const active = (await api("GET", candidates)).data.filter((c) => c.device && c.device.lifecycle !== "archived" && mapped.has(c.source_device_id))
  for (const c of active) {
    devices[c.name ?? c.device.name] = c.device.uuid
    kinds[c.device.uuid] = { kind: spec.name, name: c.name ?? c.device.name }
  }
  done(`${collecting[0] ? "collecting already" : started ? "carried on" : "created"}: ${adapter.name ?? spec.name}, ${active.length} devices, readings ${spec.readings.join(", ")}`)
}

// 2. Automations.
const settings = (await api("GET", `${path}/workflows/dag/settings`)).data
if (!settings.enabled || settings.stopped) await api("PUT", `${path}/workflows/dag/settings`, { revision: settings.revision, enabled: true, stopped: false })
const workflows = (await api("GET", `${path}/workflows?kind=all&search=${encodeURIComponent("Twin demo")}`)).data
for (const spec of AUTOMATIONS) {
  if (workflows.some((w) => w.name === spec.name && !w.archived_at)) {
    done(`automation already there: ${spec.name}`)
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
