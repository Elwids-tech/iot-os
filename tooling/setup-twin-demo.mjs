#!/usr/bin/env node
// Opt-in demo: what a digital twin of the simulated building needs from this platform.
// An outside twin reads an organization as an integration application; this script makes
// the organization worth reading. Local stack only, through the public API, safe to rerun.
//
// It does three things, each only where it is not already done:
//   1. Data sources on the OPC UA connection to the building simulator, one for each
//      kind of equipment the twin binds: zone boxes, air handling units and the floors'
//      sensor sets, with the readings the twin shows. Their devices are activated.
//   2. Three automations that raise the platform's own alerts when a simulator scenario
//      is switched on: a zone too warm, a water leak on a level, a filter alarm.
//   3. An integration application granted exactly those devices, read-only. With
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

// One kind of equipment: the example the readings are taken from, and the readings.
const SOURCES = [
  { name: "Zone boxes (twin demo)", type: "Zone box (twin demo)", example: `${level}-VAV-2`, readings: ["zone_temperature", "temperature_setpoint", "damper_position", "occupancy"] },
  { name: "Air handling units (twin demo)", type: "Air handling unit (twin demo)", example: `${level}-AHU-1`, readings: ["supply_fan_status", "supply_air_temperature", "supply_fan_fault", "filter_alarm"] },
  { name: "Floor sensors (twin demo)", type: "Floor sensors (twin demo)", example: `${level}-SEN-1`, readings: ["leak_detector", "plant_room_temperature"] },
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
  const cookie = (await context.storageState()).cookies.find((c) => c.name === "XSRF-TOKEN")
  const response = await context.fetch(path, { method, data, headers: cookie ? { "X-XSRF-TOKEN": decodeURIComponent(cookie.value) } : {} })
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
for (const spec of SOURCES) {
  const collecting = []
  for (const candidate of (await api("GET", `${path}/device-adapters`)).data.filter((a) => a.status === "running")) {
    const map = (await api("GET", `${path}/device-adapters/${candidate.uuid}`)).data.source?.point_map
    if (map?.protocol !== "opcua" || !map.equipment?.some((e) => e.display_name === spec.example)) continue
    if (spec.readings.every((key) => map.readings.some((r) => r.address?.relative_path?.at(-1)?.name === key))) collecting.push(candidate)
  }
  // Where two do, the choice must not change between runs, or the grant would: the one
  // this script named, else the oldest.
  collecting.sort((a, b) => (a.name === spec.name ? 0 : 1) - (b.name === spec.name ? 0 : 1) || String(a.created_at ?? "").localeCompare(String(b.created_at ?? "")) || a.name.localeCompare(b.name))
  let adapter = collecting[0]
  let expected = 1
  if (!adapter) {
    const box = (await api("POST", `${conn}/nodes/search`, { text: spec.example })).data.matches.find((n) => n.display_name === spec.example && n.kind !== "point")
    assert.ok(box, `${spec.example} is not on the server`)
    const children = (await api("GET", `${conn}/nodes?parent=${encodeURIComponent(`nsu=${box.namespace_uri};${box.node_id}`)}`)).data.items
    const points = spec.readings.map((key) => children.find((n) => n.name === key)).filter(Boolean)
    assert.equal(points.length, spec.readings.length, `${spec.example} lacks a reading`)
    const suggested = (await api("POST", `${conn}/point-map/suggest`, { points: points.map((p) => ({ node: `nsu=${p.namespace_uri};${p.node_id}`, name: p.name, display_name: p.display_name })) })).data
    assert.equal(suggested.refused.length, 0, "A reading cannot be stored: " + suggested.refused.map((r) => r.node).join(", "))
    const readings = suggested.readings.map((r, i) => ({ ...r, scale: 1, offset: 0, address: { relative_path: [{ namespace_uri: NS, name: points[i].name }] } }))
    const first = { source_id: box.path.map((s) => s.name).join("/"), display_name: box.display_name, address: { node_id: box.node_id, namespace_uri: box.namespace_uri, path: box.path } }
    const similar = (await api("POST", `${conn}/nodes/similar`, { equipment: { node: `nsu=${box.namespace_uri};${box.node_id}`, path: box.path }, points: readings.map((r) => ({ key: r.key, name: r.address.relative_path[0].name })), by: "names" })).data
    const others = similar.matches
      .filter((m) => m.source_id !== first.source_id && !m.missing?.length)
      .map((m) => ({ source_id: m.source_id, display_name: m.display_name, address: { ...m.address, namespace_uri: m.address.namespace_uri ?? NS, path: m.address.path.map((s) => ({ ...s, namespace_uri: s.namespace_uri ?? NS })) } }))
    const equipment = [first, ...others]
    expected = equipment.length
    const type = (await api("POST", `${path}/device-adapters/point-map/device-type`, { name: spec.type, readings: readings.map((r) => ({ key: r.key, name: r.name, data_type: r.data_type, unit: r.unit ?? null })) })).data
    const saved = (await api("POST", `${path}/device-adapters`, { request_uuid: randomUUID(), name: spec.name, artifact_uuid: type.artifact_uuid, source: { type: "opcua", connection_uuid: connection.uuid, point_map: { version: 1, protocol: "opcua", rhythm_seconds: 300, readings, equipment } } }, 201)).data
    const review = (await api("POST", `${path}/device-adapters/${saved.uuid}/test`, { draft_revision: saved.draft_revision })).data
    assert.equal(review.valid, true, "The review found problems: " + JSON.stringify(review.problems).slice(0, 400))
    await api("POST", `${path}/device-adapters/${saved.uuid}/deploy`, { request_uuid: randomUUID(), draft_revision: saved.draft_revision }, 202)
    await until(`${spec.name} collecting`, () => api("GET", `${path}/device-adapters/${saved.uuid}`), (r) => r.data.status === "running" || r.data.status === "failed", 300).then((r) => assert.equal(r.data.status, "running", "The data source failed to start"))
    adapter = saved
  }
  const candidates = `${path}/device-adapters/${adapter.uuid}/candidates`
  const sources = await until(`${spec.name} reporting`, () => api("GET", candidates), (r) => r.data.length >= expected, 150)
  const waiting = sources.data.filter((c) => !c.device && !c.in_use_in)
  if (waiting.length) {
    const started = (await api("POST", `${candidates}/activate`, { sources: waiting.map((c) => ({ candidate_uuid: c.uuid })) }, 202)).data
    const batch = await until(`${spec.name} activating`, () => api("GET", `${candidates}/activations/${started.uuid}`), (r) => r.data.status === "done" || r.data.status === "failed", 200)
    assert.equal(batch.data.results.filter((r) => r.outcome === "failed").length, 0, "A device could not be activated")
  }
  const active = (await api("GET", candidates)).data.filter((c) => c.device)
  for (const c of active) devices[c.name ?? c.device.name] = c.device.uuid
  done(`${collecting[0] ? "collecting already" : "created"}: ${adapter.name ?? spec.name}, ${active.length} devices, readings ${spec.readings.join(", ")}`)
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

// 3. The application: exactly these devices, read-only.
const granted = Object.values(devices).sort()
const name = arg("application", "Twin Studio demo")
let application = (await api("GET", `${path}/applications`)).data.find((a) => a.name === name && !a.revoked_at)
if (!application) {
  application = (await api("POST", `${path}/applications`, { name, abilities: ABILITIES, device_uuids: granted }, 201)).data
  done(`application created: ${name}, ${granted.length} devices`)
} else if (JSON.stringify([...(application.device_uuids ?? [])].sort()) !== JSON.stringify(granted) || JSON.stringify([...application.abilities].sort()) !== JSON.stringify([...ABILITIES].sort())) {
  // Changing a grant ends the application's token, so it is changed only when it differs.
  application = (await api("PUT", `${path}/applications/${application.uuid}`, { revision: application.revision, name, abilities: ABILITIES, device_uuids: granted })).data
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
