#!/usr/bin/env node
// Checks the figures by place that agents and the assistant get on a running local stack
// (spec 046 story 8, SC-015).
//
//   node tooling/verify-places.mjs             make a plant with known readings, ask through an
//                                              agent's connection, compare, and take it away
//   node tooling/verify-places.mjs --keep      leave the plant there, for the assistant or a look
//   node tooling/verify-places.mjs --measure   how long 30, 50 and 100 meters take over a month
//                                              at a reading a minute. It writes 6 million
//                                              readings, and stops when a disk runs low
//   node tooling/verify-places.mjs --clean     take the plant away
//
// Options: --organization acme-manufacturing --email shared.operator@example.test
//   --base http://localhost:8001 --container iot-os-dev-timescaledb-1
// SEED_PASSWORD when the stack was seeded with another password. AI apps are switched on for the
// organization while this runs, and set back.
//
// The plant has three levels: two lines with cells, and a store. Its meters are of two makes
// that name energy differently, one counts in another unit, one was silent for four days, one
// moved between the lines, and a main meter stands above them all. Nothing here uses the
// platform to say what is right.
import assert from "node:assert/strict"
import { execFile, execFileSync, spawn } from "node:child_process"
import { createHash, randomBytes } from "node:crypto"
import { once } from "node:events"
import { homedir } from "node:os"
import { promisify } from "node:util"
import { portalSession } from "./lib/portal-session.mjs"

function arg(name, fallback) {
  const at = process.argv.indexOf(`--${name}`)
  return at > 0 ? process.argv[at + 1] : fallback
}
const has = name => process.argv.includes(`--${name}`)
const base = arg("base", "http://localhost:8001")
const container = arg("container", "iot-os-dev-timescaledb-1")
const slug = arg("organization", "acme-manufacturing")
if (!["localhost", "127.0.0.1", "[::1]"].includes(new URL(base).hostname)) throw new Error("This check writes readings: it runs on a local stack only.")

const client = ["exec", "-i", container, "sh", "-c", 'exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -qAt -v ON_ERROR_STOP=1 "$@"', "psql"]
const sql = text => execFileSync("docker", client, { input: text, encoding: "utf8", maxBuffer: 1 << 28 }).trim()
const later = text => promisify(execFile)("docker", [...client, "-c", text])
const organization = sql(`select uuid from public.organizations where slug = '${slug.replaceAll("'", "''")}'`)
if (!organization) throw new Error(`There is no organization ${slug}.`)
const owner = `(select id from public.organizations where uuid = '${organization}')`

const CODE = "PLCCHK"
const uuid = name => {
  const hash = createHash("sha256").update(`${CODE} ${name}`).digest("hex")
  return `${hash.slice(0, 8)}-${hash.slice(8, 12)}-4${hash.slice(13, 16)}-8${hash.slice(17, 20)}-${hash.slice(20, 32)}`
}
const quoted = text => (text === null ? "null" : `'${text.replaceAll("'", "''")}'`)

const HOUR = 3_600_000, DAY = 24 * HOUR, STEP = 600_000
const now = new Date()
const month = back => Date.UTC(now.getUTCFullYear(), now.getUTCMonth() - back, 1)
const MONTH = { from: month(1), to: month(0) }, BEFORE = { from: month(2), to: month(1) }
const START = BEFORE.from - DAY
const at = moment => new Date(moment).toISOString()
const day = n => MONTH.from + n * DAY

// The makes: what each calls its readings.
const reading = (make, key, label, unit, more) => ({ uuid: uuid(`${make} ${key}`), key, label, unit, data_type: "number", ...more })
const makes = {
  one: { name: "Place check meter, make one", parameters: [reading("one", "energy", "Energy", "kWh", { kind: "counter" })] },
  two: { name: "Place check meter, make two", parameters: [reading("two", "import", "Energy import", "kWh", { kind: "counter" }), reading("two", "export", "Energy export", "kWh", { kind: "counter" })] },
  big: { name: "Place check meter, in MWh", parameters: [reading("big", "energy", "Energy", "MWh", { kind: "counter" })] },
  air: { name: "Place check sensor", parameters: [reading("air", "temperature", "Air temperature", "°C")] },
}
const energyOf = make => makes[make].parameters[0].uuid

const types = { line: "Place check line", cell: "Place check cell" }
const places = [
  ["plant", "Place check plant", "site", null], ["line1", "Line 1", "line", "plant"], ["line2", "Line 2", "line", "plant"], ["store", "Store", "line", "plant"],
  ["cell1", "Cell 1", "cell", "line1"], ["cell2", "Cell 2", "cell", "line1"], ["cell3", "Cell 3", "cell", "line2"],
].map(([key, name, type, parent]) => ({ key, name, type, parent }))
const under = (key, top) => key === top || (key !== null && under(places.find(place => place.key === key).parent, top))

const wave = (moment, hours) => Math.sin((moment / HOUR / hours) * 2 * Math.PI)
/** A meter uses `rate` in ten minutes: more by day, and `grown` times as much in the last month. */
const meter = (key, make, place, rate, grown = 1, more = {}) => ({ key, make, place, unit: makes[make].parameters[0].unit, reading: energyOf(make),
  use: moment => rate * (moment >= MONTH.from ? grown : 1) * (1 + 0.5 * wave(moment, 24)), first: 1000 * rate, ...more })
const sensor = (key, place, middle, more = {}) => ({ key, make: "air", place, unit: "°C", reading: energyOf("air"), value: moment => middle + 2 * wave(moment, 24), ...more })
const devices = has("measure")
  ? Array.from({ length: 100 }, (_, i) => ({ key: `load ${i + 1}`, make: "one", place: ["cell1", "cell2", "cell3", "store"][i % 4], reading: energyOf("one"), unit: "kWh" }))
  : [
      meter("oven 1", "one", "cell1", 3), meter("oven 2", "one", "cell1", 2, 1.1), meter("press", "two", "cell2", 4, 0.9),
      meter("saw", "one", "line1", 1, 1, { silent: [day(9), day(13)] }),
      meter("mixer", "two", "cell3", 5, 1.6), meter("compressor", "one", "cell3", 2.5, 1.1, { moved: { from: "line1", at: day(16) + 9 * HOUR } }),
      meter("furnace", "big", "cell3", 0.006), meter("main meter", "one", "plant", 19, 1.15),
      sensor("cold store north", "store", 4), sensor("cold store south", "store", 6), sensor("line air", "line1", 21),
    ]
const named = key => devices.find(device => device.key === key)
const nameOf = ({ key }) => `Place check ${key}`

function readingsOf(device) {
  const points = []
  let register = device.first
  for (let moment = START; moment < MONTH.to; moment += STEP) {
    if (device.use) register += device.use(moment)
    if (device.silent && moment >= device.silent[0] && moment < device.silent[1]) continue
    points.push([moment, Math.round((device.use ? register : device.value(moment)) * 1000) / 1000])
  }
  return points
}

function clean() {
  const mine = `(select id from public.devices where code like '${CODE}-%')`
  const found = sql(`select string_agg(quote_literal(uuid), ',') from public.devices where code like '${CODE}-%'`)
  if (found) sql(`delete from device_runtime.observations where organization_uuid = '${organization}' and device_uuid in (${found})`)
  const all = places.map(({ key }) => quoted(uuid(key)))
  sql(`delete from public.entity_placements where device_id in ${mine};
    delete from public.device_configurations where device_id in ${mine};
    delete from public.devices where id in ${mine};
    delete from public.device_profile_artifacts where device_profile_id in (select id from public.device_profiles where code like '${CODE}-%');
    delete from public.device_profiles where code like '${CODE}-%';
    delete from public.entity_closure where descendant_id in (select id from public.entities where uuid in (${all}));
    ${places.toReversed().map(({ key }) => `delete from public.entities where uuid = '${uuid(key)}';`).join("\n")}
    delete from public.entity_types where uuid in (${Object.keys(types).map(key => quoted(uuid(`type ${key}`)))})`)
}

/** The plant and its devices, which the runtime does not know: figures read only what is stored. */
function build() {
  const made = []
  for (const [key, name] of Object.entries(types)) {
    made.push(`insert into public.entity_types (uuid, organization_id, key, name, parent_type_keys, member_type_keys, accepts_devices, preset_keys, created_at, updated_at)
      values ('${uuid(`type ${key}`)}', ${owner}, 'place_check_${key}', '${name}', '["site"]', '[]', true, '[]', now(), now())`)
  }
  const pathOf = key => {
    const { name, parent } = places.find(place => place.key === key)
    return [...(parent ? [pathOf(parent)] : []), name.replaceAll(" ", "")].join("/")
  }
  for (const { key, name, type, parent } of places) {
    const kind = types[type] ? `(select id from public.entity_types where uuid = '${uuid(`type ${type}`)}')` : `(select id from public.entity_types where key = 'site' and organization_id = ${owner})`
    made.push(`insert into public.entities (uuid, organization_id, entity_type_id, parent_id, name, path_name, depth, path, created_at, updated_at)
      values ('${uuid(key)}', ${owner}, ${kind}, ${parent ? `(select id from public.entities where uuid = '${uuid(parent)}')` : "null"}, '${name}', '${name.replaceAll(" ", "")}', ${pathOf(key).split("/").length - 1}, '${pathOf(key)}', now(), now())`)
    made.push(`insert into public.entity_closure (ancestor_id, descendant_id, depth) select id, id, 0 from public.entities where uuid = '${uuid(key)}'
      ${parent ? `union all select c.ancestor_id, e.id, c.depth + 1 from public.entity_closure c, public.entities e where e.uuid = '${uuid(key)}' and c.descendant_id = e.parent_id` : ""}`)
  }
  for (const [key, { name, parameters }] of Object.entries(makes)) {
    made.push(`with profile as (insert into public.device_profiles (uuid, organization_id, code, name, status, revision, created_at, updated_at)
        values ('${uuid(`profile ${key}`)}', ${owner}, '${CODE}-${key}', '${name}', 'published', 1, now(), now()) returning id)
      insert into public.device_profile_artifacts (uuid, device_profile_id, revision, definition_hash, definition, compiled_at, created_at, updated_at)
      select '${uuid(`artifact ${key}`)}', id, 1, repeat('c', 64), ${quoted(JSON.stringify({ parameters }))}, now(), now(), now() from profile`)
  }
  for (const device of devices) {
    const configuration = uuid(`${device.key} configuration`)
    const placed = (place, from, to) => `insert into public.entity_placements (uuid, organization_id, device_id, entity_id, started_at, ended_at)
      select gen_random_uuid(), ${owner}, d.id, e.id, ${from}, ${to} from public.devices d, public.entities e where d.uuid = '${uuid(device.key)}' and e.uuid = '${uuid(place)}'`
    const moved = device.moved && quoted(at(device.moved.at))
    made.push(`with device as (
        insert into public.devices (uuid, organization_id, code, name, lifecycle, deployment_status, deployment_generation, entity_id, applied_configuration_uuid, desired_configuration_uuid, last_applied_configuration_uuid, created_at, updated_at)
        select '${uuid(device.key)}', ${owner}, '${CODE}-${device.key.replaceAll(" ", "-")}', '${nameOf(device)}', 'active', 'applied', 1, e.id, '${configuration}', '${configuration}', '${configuration}', now(), now() from public.entities e where e.uuid = '${uuid(device.place)}'
        returning id)
      insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at)
      select '${configuration}', device.id, a.id, 1, repeat('c', 64), jsonb_build_object('profile_canonical_json', a.definition::text), now() from device, public.device_profile_artifacts a where a.uuid = '${uuid(`artifact ${device.make}`)}'`)
    if (moved) made.push(placed(device.moved.from, "null", moved))
    made.push(placed(device.place, moved ?? "null", "null"))
  }
  sql(`begin; ${made.join(";\n")}; commit`)
}

async function write() {
  // Received now, so the rows are in a part of the history that is not compressed.
  const received = at(Date.now())
  const copy = spawn("docker", [...client, "-c", "copy device_runtime.observations (event_uuid, organization_uuid, device_uuid, configuration_uuid, parameter_uuid, received_at, observed_at, reading) from stdin with (format csv, delimiter E'\\t', quote E'\\x01')"], { stdio: ["pipe", "inherit", "inherit"] })
  const done = once(copy, "close")
  let count = 0
  for (const device of devices) {
    const lines = readingsOf(device).map(([moment, value]) => [uuid(`event ${++count}`), organization, uuid(device.key), uuid(`${device.key} configuration`), device.reading, received, at(moment),
      JSON.stringify({ value, unit: device.unit, data_type: "number", quality: "good" })].join("\t"))
    if (!copy.stdin.write(lines.join("\n") + "\n")) await once(copy.stdin, "drain")
  }
  copy.stdin.end()
  const [code] = await done
  assert.equal(code, 0, "The readings were not written.")
  console.log(`a plant of ${places.length} places and ${devices.length} devices, with ${count} readings`)
}

/** An agent's connection to the organization, as its owner approves one. */
async function connect() {
  const allowed = sql(`select agent_access_enabled from public.organizations where uuid = '${organization}'`) === "t"
  if (!allowed) sql(`update public.organizations set agent_access_enabled = true where uuid = '${organization}'`)
  const session = await portalSession(base, { email: arg("email", "shared.operator@example.test"), password: process.env.SEED_PASSWORD ?? "password" })
  const json = { "Content-Type": "application/json", Accept: "application/json" }
  const back = "http://127.0.0.1:50000/callback", verifier = randomBytes(48).toString("base64url")
  const registered = await (await fetch(`${base}/oauth/register`, { method: "POST", headers: json, body: JSON.stringify({ client_name: "Place check", redirect_uris: [back] }) })).json()
  const close = () => {
    const of = `'${registered.client_id}'`
    sql(`delete from public.agent_connections where oauth_client_id = ${of}; delete from public.oauth_auth_codes where client_id = ${of};
      delete from public.oauth_refresh_tokens where access_token_id in (select id from public.oauth_access_tokens where client_id = ${of});
      delete from public.oauth_access_tokens where client_id = ${of}; delete from public.oauth_clients where id = ${of}`)
    if (!allowed) sql(`update public.organizations set agent_access_enabled = false where uuid = '${organization}'`)
  }
  try {
    assert.ok(registered.client_id, `The agent was not registered: ${JSON.stringify(registered)}`)
    const challenge = createHash("sha256").update(verifier).digest("base64url")
    await session("GET", `${base}/oauth/authorize?${new URLSearchParams({ response_type: "code", client_id: registered.client_id, redirect_uri: back, code_challenge: challenge, code_challenge_method: "S256", state: "check", scope: "mcp:use" })}`)
    const { data: waiting } = await (await session("GET", `${base}/api/v1/agent-authorizations/current`)).json()
    const approved = await (await session("POST", `${base}/api/v1/agent-authorizations/approve`, { auth_token: waiting.auth_token, organization_uuid: organization, access_level: "read" })).json()
    const address = Object.values(approved.data ?? {}).find(value => typeof value === "string" && value.startsWith(back))
    assert.ok(address, `The connection was not approved: ${approved.message ?? "no address to go back to"}`)
    const token = await (await fetch(`${base}/oauth/token`, { method: "POST", headers: { "Content-Type": "application/x-www-form-urlencoded", Accept: "application/json" },
      body: new URLSearchParams({ grant_type: "authorization_code", client_id: registered.client_id, code: new URL(address).searchParams.get("code"), redirect_uri: back, code_verifier: verifier }) })).json()
    assert.ok(token.access_token, `There is no token: ${token.error_description ?? token.message}`)
    let calls = 0
    const ask = async (name, given) => {
      const response = await fetch(`${base}/mcp`, { method: "POST", headers: { "Content-Type": "application/json", Accept: "application/json, text/event-stream", Authorization: `Bearer ${token.access_token}` },
        body: JSON.stringify({ jsonrpc: "2.0", id: ++calls, method: "tools/call", params: { name, arguments: given } }) })
      const text = await response.text()
      const { result, error } = JSON.parse(text.startsWith("{") ? text : text.split("\n").find(line => line.startsWith("data: ")).slice(6))
      assert.ok(result, `${name}: ${response.status} ${JSON.stringify(error)}`)
      const answer = JSON.parse(result.content[0].text)
      return { data: answer.data, refused: result.isError ? (answer.error ?? answer) : null, size: result.content[0].text.length }
    }
    return { ask, close }
  } catch (error) {
    close()
    throw error
  }
}

let failures = 0, compared = 0
function same(what, got, want, off = 0.011) {
  compared++
  const right = typeof want === "number" ? typeof got === "number" && Math.abs(got - want) <= Math.max(off, Math.abs(want) * 1e-6) : JSON.stringify(got) === JSON.stringify(want)
  if (right) return
  failures++
  console.error(`FAIL ${what}: ${JSON.stringify(got)}, expected ${JSON.stringify(want)}`)
}

// What is right, from the readings alone.
const known = new Map()
const pointsOf = device => known.get(device.key) ?? known.set(device.key, readingsOf(device)).get(device.key)
const sum = list => list.reduce((a, b) => a + b, 0)
const used = (device, { from, to }) => {
  const last = moment => pointsOf(device).findLast(([at]) => at < moment)[1]
  return last(to) - last(from)
}
const averageOf = (device, { from, to }) => {
  const inside = pointsOf(device).filter(([moment]) => moment >= from && moment < to)
  return sum(inside.map(([, value]) => value)) / inside.length
}
const inside = top => devices.filter(device => device.unit === "kWh" && device.key !== "main meter" && under(device.place, top))
const usedIn = (top, period) => sum(inside(top).map(device => used(device, period)))
const period = { from: at(MONTH.from), to: at(MONTH.to), compared_from: at(BEFORE.from), compared_to: at(BEFORE.to) }
const plant = [{ entity_uuid: uuid("plant") }], energies = [energyOf("one"), energyOf("two"), energyOf("big")]

async function check(ask) {
  const asks = async (name, given) => {
    const { data, refused } = await ask(name, given)
    assert.equal(refused, null, `${name}: ${JSON.stringify(refused)}`)
    return data
  }
  const listed = await asks("list_places", { entity_uuid: uuid("plant"), levels: 2 })
  same("places below the plant", listed.places.length, 6)
  same("devices of line 1", listed.places.find(place => place.name === "Line 1").devices, 5)
  const found = await asks("find_readings", { within: plant, search: "energy" })
  const own = found.readings.flatMap(one => one.for_each_profile.map(each => each.parameter_uuid))
  for (const one of energies) same("an energy reading found", own.includes(one), true)
  same("devices without an energy reading", found.devices_without_one.devices, 3)

  const lines = await asks("group_figures", { within: plant, by: "places", figure: "total", readings: energies, ...period })
  same("unit", lines.unit, "kWh")
  for (const [key, name] of [["line1", "Line 1"], ["line2", "Line 2"]]) {
    const group = lines.groups.find(one => one.place?.name === name)
    same(`use of ${name}`, group?.value, usedIn(key, MONTH))
    same(`use of ${name} in the month before`, group?.compared, usedIn(key, BEFORE))
    same(`share of ${name}`, group?.share_percent, (usedIn(key, MONTH) / usedIn("plant", MONTH)) * 100, 0.06)
    same(`part of the change of ${name}`, group?.part_of_change_percent, ((usedIn(key, MONTH) - usedIn(key, BEFORE)) / (usedIn("plant", MONTH) - usedIn("plant", BEFORE))) * 100, 0.06)
  }
  same("the largest is first", lines.groups[0].place.name, usedIn("line1", MONTH) > usedIn("line2", MONTH) ? "Line 1" : "Line 2")
  same("all together", lines.together.value, usedIn("plant", MONTH))
  const [above] = lines.above_others
  same("the main meter", above?.value, used(named("main meter"), MONTH))
  same("what no other meter measured", above?.difference, used(named("main meter"), MONTH) - usedIn("plant", MONTH))
  same("the other unit", lines.not_in_it.find(one => one.why === "other_unit")?.names, [nameOf(named("furnace"))])
  same("what moved", lines.moved.map(one => one.from.split("/").at(-1)), ["Line1"])
  same("the silent meter is named", lines.notes.some(note => note.code === "low_coverage" && JSON.stringify(note).includes(nameOf(named("saw")))), true)

  const cells = await asks("group_figures", { within: plant, by: "places", level: uuid("type cell"), figure: "total", readings: energies, ...period })
  for (const [key, name] of [["cell1", "Cell 1"], ["cell2", "Cell 2"], ["cell3", "Cell 3"]]) same(`use of ${name}`, cells.groups.find(one => one.place?.name === name)?.value, usedIn(key, MONTH))
  same("above the cells", cells.directly_here?.value, used(named("saw"), MONTH))
  const together = await asks("group_figures", { within: plant, by: "places", figure: "total", readings: energies, count_together: [uuid("main meter")], ...period })
  same("with the main meter in the sum", together.together.value, usedIn("plant", MONTH) + used(named("main meter"), MONTH))

  const each = await asks("group_figures", { within: [{ entity_uuid: uuid("line2") }], by: "devices", figure: "total", readings: energies, ...period })
  same("the device that stands out", each.groups[0].device?.name, nameOf(named("mixer")))
  same("its use", each.groups[0].value, used(named("mixer"), MONTH))
  const kinds = await asks("group_figures", { within: plant, by: "profiles", figure: "total", readings: energies, ...period })
  same("use of the second make", kinds.groups.find(one => one.name === makes.two.name || one.profile?.name === makes.two.name)?.value, used(named("press"), MONTH) + used(named("mixer"), MONTH))

  const air = await asks("group_figures", { within: plant, by: "places", figure: "average", readings: [energyOf("air")], ...period })
  const stores = devices.filter(device => device.place === "store")
  same("average of the store", air.groups.find(one => one.place?.name === "Store")?.value, sum(stores.map(device => averageOf(device, MONTH))) / 2)
  const warm = await asks("group_figures", { within: [{ entity_uuid: uuid("store") }], by: "devices", figure: "time_above", limit: 5, readings: [energyOf("air")], from: period.from, to: period.to })
  for (const store of stores) {
    const points = pointsOf(store).filter(([moment]) => moment >= MONTH.from && moment < MONTH.to)
    same(`time above of ${store.key}`, warm.groups.find(one => one.device?.name === nameOf(store))?.value, points.filter(([, value]) => value >= 5).length * STEP / 1000, 1)
  }
  if (failures) throw new Error(`${failures} of ${compared} are not right.`)
  console.log(`PASS ${compared} answers about ${at(MONTH.from).slice(0, 7)} and the month before`)
}

/** Both the database's disk and this computer's, which Docker's disk file grows on, in GB. */
function roomLeft() {
  const free = text => Number(text.trim().split("\n").at(-1).split(/\s+/)[3]) / 1048576
  return Math.min(free(execFileSync("df", ["-Pk", homedir()], { encoding: "utf8" })), free(execFileSync("docker", ["exec", container, "df", "-Pk", "/var/lib/postgresql/data"], { encoding: "utf8" })))
}
const ROOM = 12

/** A reading a minute of each meter over the month, and of the first fifty over the one before. */
async function load() {
  const started = Date.now()
  for (let from = BEFORE.from - DAY; from < MONTH.to; from += 2 * DAY) {
    if (roomLeft() < ROOM) throw new Error(`Less than ${ROOM} GB is free, so the measurement stopped.`)
    const to = Math.min(from + 2 * DAY, MONTH.to), of = devices.slice(0, to > MONTH.from ? 100 : 50)
    await Promise.all([0, 1].map(half => later(`insert into device_runtime.observations (event_uuid, organization_uuid, device_uuid, configuration_uuid, parameter_uuid, received_at, observed_at, reading)
      select gen_random_uuid(), '${organization}', device, configuration, '${energyOf("one")}', at, at, jsonb_build_object('value', round((extract(epoch from at) - ${START / 1000}) / 600 * n, 3), 'unit', 'kWh', 'quality', 'good', 'data_type', 'number')
      from (values ${of.map(({ key }, i) => `('${uuid(key)}'::uuid, '${uuid(`${key} configuration`)}'::uuid, ${i + 1})`).filter((_, i) => i % 2 === half)}) as of(device, configuration, n),
        generate_series(to_timestamp(${from / 1000}), to_timestamp(${to / 1000 - 1}), interval '1 minute') at`)))
    sql(`set client_min_messages = warning; select count(compress_chunk(c, true)) from show_chunks('device_runtime.observations', newer_than => to_timestamp(${from / 1000 - 86400}), older_than => least(to_timestamp(${to / 1000 + 86400}), now() - interval '2 days')) c`)
  }
  console.log(`readings written in ${Math.round((Date.now() - started) / 1000)} s; ${roomLeft().toFixed(0)} GB free`)
}
async function measure(ask) {
  for (const [count, more, title] of [[30, {}, "over a month"], [50, {}, "over a month"], [100, {}, "over a month"], [30, period, "over a month and the one before"], [50, period, "over a month and the one before"]]) {
    const profile = devices.slice(0, count), took = []
    // A place has as many as it has, so the first so many are tagged for this question.
    sql(`update public.devices set entity_id = case when uuid in (${profile.map(({ key }) => quoted(uuid(key)))}) then (select id from public.entities where uuid = '${uuid("cell1")}') else (select id from public.entities where uuid = '${uuid("store")}') end where code like '${CODE}-%'`)
    for (let n = 0; n < 5; n++) {
      const started = Date.now()
      const { data, refused, size } = await ask("group_figures", { within: [{ entity_uuid: uuid("line1") }], by: "devices", figure: "total", readings: [energyOf("one")], from: period.from, to: period.to, ...more })
      took.push((Date.now() - started) / 1000)
      if (refused) {
        console.log(`${count} meters ${title}: ${JSON.stringify(refused).slice(0, 200)} after ${took.at(-1).toFixed(1)} s`)
        break
      }
      assert.equal(data.together.devices, count)
      if (n === 4) console.log(`${count} meters ${title}: ${took.map(each => each.toFixed(1)).join(", ")} s; ${size} characters`)
    }
  }
}

clean()
if (has("clean")) {
  console.log("the plant and its readings are gone")
} else {
  let agent
  try {
    build()
    await (has("measure") ? load() : write())
    agent = await connect()
    await (has("measure") ? measure(agent.ask) : check(agent.ask))
  } finally {
    agent?.close()
    if (!has("keep")) clean()
  }
}
