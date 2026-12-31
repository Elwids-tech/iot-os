#!/usr/bin/env node
// Checks the figures of management reports on a running local stack (spec 046, SC-003).
//
//   node tooling/verify-reports.mjs --prepare   make devices with known readings, then check
//   node tooling/verify-reports.mjs             check again: reports are made through the API,
//                                               compared with figures worked out here, and issued.
//                                               --keep <folder> leaves their PDFs there
//   node tooling/verify-reports.mjs --measure   how long reports take over a reading a minute, a
//                                               reading a second, and 30 devices. It writes 2.5
//                                               million readings, and stops when a disk runs low
//   node tooling/verify-reports.mjs --schedule  schedules that fall due while the scheduler and the
//                                               worker are killed: every period once, one email
//                                               for each (SC-009), then 50 monthly reports due
//                                               together, timed. Needs --prepare before it
//   node tooling/verify-reports.mjs --send      an issued edition sent to forty addresses while the
//                                               worker is killed: nobody gets it twice. Then one
//                                               that is sent by itself, and one that waits because
//                                               readings are missing. Needs --prepare before it
//   node tooling/verify-reports.mjs --clean     take the devices, readings and reports away
//
// Options: --organization acme-manufacturing --email shared.operator@example.test
//   --base http://localhost:8001 --container iot-os-dev-timescaledb-1 --worker iot-os-dev-reports-worker-1
//   --scheduler iot-os-dev-scheduler-1 --mailpit http://localhost:8026
// SEED_PASSWORD when the stack was seeded with another password.
//
// The devices are ten meters (one silent for four days), two cold stores (one silent for thirty
// hours) and a compressor, with a reading every ten minutes for the last two whole months, in a
// zone that changes its clocks. Nothing here uses the platform to say what is right.
import assert from "node:assert/strict"
import { execFile, execFileSync, spawn } from "node:child_process"
import { createHash } from "node:crypto"
import { once } from "node:events"
import { writeFileSync } from "node:fs"
import { homedir } from "node:os"
import { join } from "node:path"
import { setTimeout as delay } from "node:timers/promises"
import { promisify } from "node:util"
import { portalSession } from "./lib/portal-session.mjs"

function arg(name, fallback) {
  const at = process.argv.indexOf(`--${name}`)
  return at > 0 ? process.argv[at + 1] : fallback
}
const has = name => process.argv.includes(`--${name}`)
const base = arg("base", "http://localhost:8001")
const container = arg("container", "iot-os-dev-timescaledb-1")
const worker = arg("worker", "iot-os-dev-reports-worker-1")
const slug = arg("organization", "acme-manufacturing")
if (!["localhost", "127.0.0.1", "[::1]"].includes(new URL(base).hostname)) throw new Error("This check writes readings: it runs on a local stack only.")

const client = ["exec", "-i", container, "sh", "-c", 'exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -qAt -v ON_ERROR_STOP=1 "$@"', "psql"]
const sql = text => execFileSync("docker", [...client, "-c", text], { encoding: "utf8", maxBuffer: 1 << 28 }).trim()
const later = text => promisify(execFile)("docker", [...client, "-c", text])
const organization = sql(`select uuid from public.organizations where slug = '${slug.replaceAll("'", "''")}'`)
if (!organization) throw new Error(`There is no organization ${slug}.`)

const CODE = "RPTCHK"
const uuid = name => {
  const hash = createHash("sha256").update(`${CODE} ${name}`).digest("hex")
  return `${hash.slice(0, 8)}-${hash.slice(8, 12)}-4${hash.slice(13, 16)}-8${hash.slice(17, 20)}-${hash.slice(20, 32)}`
}

// Days of the report's zone.
const ZONE = "Europe/Berlin"
const DAY = 86_400_000
const STEP = 600_000
const clock = new Intl.DateTimeFormat("en-CA", { timeZone: ZONE, hourCycle: "h23", year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" })
const localOf = at => Object.fromEntries(clock.formatToParts(at).map(part => [part.type, Number(part.value)]))
const offset = at => {
  const p = localOf(at)
  return Date.UTC(p.year, p.month - 1, p.day, p.hour, p.minute) - Math.floor(at / 60_000) * 60_000
}
/** The moment a date begins in the zone. */
const midnight = date => {
  const guess = date - offset(date)
  return date - offset(guess)
}
const today = localOf(Date.now())
const month = back => Date.UTC(today.year, today.month - 1 - back, 1)
const written = date => new Date(date).toISOString().slice(0, 10)
const MONTH = { from: month(1), to: month(0) }
const BEFORE = { from: month(2), to: month(1) }
/** The week the clocks change in, where the two months have one with a week before it; else the last whole week. */
function weekToCheck() {
  let last
  for (let date = BEFORE.from + 7 * DAY; date + 7 * DAY <= MONTH.to; date += DAY) {
    if (new Date(date).getUTCDay() !== 1) continue
    last = { from: date, to: date + 7 * DAY, changes: midnight(date + 7 * DAY) - midnight(date) !== 7 * DAY }
    if (last.changes) break
  }
  return last
}
const WEEK = weekToCheck()

// The machines, and what each reads at a moment.
const ENERGY = uuid("energy"), AIR = uuid("air"), RUNNING = uuid("running")
const LIMIT = -18
const wave = (at, hours) => Math.sin((at / 3_600_000 / hours) * 2 * Math.PI)
const meters = Array.from({ length: 10 }, (_, i) => ({
  name: `Report check meter ${i + 1}`, key: `meter ${i + 1}`, reading: ENERGY, unit: "kWh", type: "number", first: 1000 * (i + 1),
  // What it used in ten minutes: more by day, and less in the last month than in the one before.
  use: at => (i + 1) * (at >= midnight(MONTH.from) ? 0.9 : 1) * (1 + 0.5 * wave(at + i * 3_600_000, 24)),
  silent: i === 2 ? [midnight(MONTH.from + 11 * DAY), midnight(MONTH.from + 15 * DAY)] : null,
}))
const stores = [0, 1].map(i => ({
  name: `Report check store ${i + 1}`, key: `store ${i + 1}`, reading: AIR, unit: "°C", type: "number",
  value: at => -21 + 1.2 * wave(at, 24) + ((Math.floor(at / STEP) + 40 * i) % (i ? 610 : 433) < (i ? 5 : 3) ? 4 : 0),
  silent: i === 1 ? [midnight(MONTH.from + 4 * DAY), midnight(MONTH.from + 4 * DAY) + 30 * 3_600_000] : null,
}))
const compressor = { name: "Report check compressor", key: "compressor", reading: RUNNING, unit: null, type: "boolean", value: at => (Math.floor(at / STEP) % 37) * 7 % 37 < 14 }
const machines = [...meters, ...stores, compressor]
const START = midnight(BEFORE.from) - DAY, END = midnight(MONTH.to)

function readingsOf(machine) {
  const points = []
  let register = machine.first
  for (let at = START; at < END; at += STEP) {
    if (machine.use) register += machine.use(at)
    if (machine.silent && at >= machine.silent[0] && at < machine.silent[1]) continue
    points.push([at, machine.use ? Math.round(register * 1000) / 1000 : machine.type === "boolean" ? machine.value(at) : Math.round(machine.value(at) * 100) / 100])
  }
  return points
}

const parameters = [
  { uuid: ENERGY, key: "energy", label: "Energy", data_type: "number", unit: "kWh", kind: "counter" },
  { uuid: AIR, key: "air_temperature", label: "Air temperature", data_type: "number", unit: "°C" },
  { uuid: RUNNING, key: "running", label: "Running", data_type: "boolean", display: { states: [{ value: true, label: "Runs" }, { value: false, label: "Stopped" }] } },
]
const quoted = text => `'${text.replaceAll("'", "''")}'`

/** Registers devices that the runtime does not know: a report reads only what is stored of them. */
function register(list) {
  for (const { name, key } of list) {
    const device = uuid(key), configuration = uuid(`${key} configuration`)
    sql(`with device as (
      insert into public.devices (uuid, organization_id, code, name, lifecycle, deployment_status, deployment_generation, applied_configuration_uuid, desired_configuration_uuid, last_applied_configuration_uuid, created_at, updated_at)
      select '${device}', id, '${CODE}-${key.toUpperCase().replaceAll(" ", "-")}', ${quoted(name)}, 'active', 'applied', 1, '${configuration}', '${configuration}', '${configuration}', now(), now() from public.organizations where uuid = '${organization}'
      on conflict (uuid) do nothing returning id)
      insert into public.device_configurations (uuid, device_id, device_profile_artifact_id, revision, definition_hash, definition, created_at)
      select '${configuration}', id, (select min(id) from public.device_profile_artifacts), 1, repeat('c', 64), jsonb_build_object('profile_canonical_json', ${quoted(JSON.stringify({ parameters }))}::text), now() from device`)
  }
}

function clean() {
  const reports = `(select id from public.reports where title like 'Report check%')`
  sql(`delete from public.reports where id in ${reports}`)
  const devices = sql(`select string_agg(quote_literal(uuid), ',') from public.devices where code like '${CODE}-%'`)
  if (!devices) return
  sql(`delete from device_runtime.observations where organization_uuid = '${organization}' and device_uuid in (${devices})`)
  sql(`delete from public.device_configurations where device_id in (select id from public.devices where uuid in (${devices}))`)
  sql(`delete from public.devices where uuid in (${devices})`)
}

async function prepare() {
  clean()
  register(machines)
  // Received now, so the rows are in a part of the history that is not compressed.
  const received = new Date().toISOString()
  const copy = spawn("docker", [...client, "-c", "copy device_runtime.observations (event_uuid, organization_uuid, device_uuid, configuration_uuid, parameter_uuid, received_at, observed_at, reading) from stdin with (format csv, delimiter E'\\t', quote E'\\x01')"], { stdio: ["pipe", "inherit", "inherit"] })
  const done = once(copy, "close")
  let count = 0
  for (const machine of machines) {
    const lines = readingsOf(machine).map(([at, value]) => {
      count++
      return [uuid(`event ${count}`), organization, uuid(machine.key), uuid(`${machine.key} configuration`), machine.reading, received, new Date(at).toISOString(),
        JSON.stringify({ value, unit: machine.unit, data_type: machine.type, quality: "good" })].join("\t")
    })
    if (!copy.stdin.write(lines.join("\n") + "\n")) await once(copy.stdin, "drain")
  }
  copy.stdin.end()
  const [code] = await done
  assert.equal(code, 0, "The readings were not written.")
  console.log(`prepared ${machines.length} devices with ${count} readings`)
}

// What is right, from the readings alone. A value holds until the next one, and at most three
// times the usual ten minutes; a counter's use counts when it is reported.
const known = new Map()
const pointsOf = machine => known.get(machine.key) ?? known.set(machine.key, readingsOf(machine)).get(machine.key)
const spanOf = ({ from, to }) => [midnight(from), midnight(to)]
const within = (machine, period) => {
  const [from, to] = spanOf(period)
  return pointsOf(machine).filter(([at]) => at >= from && at < to)
}
const held = (machine, period) => {
  const points = within(machine, period), [, to] = spanOf(period)
  return points.map(([at, value], i) => [value, Math.min((points[i + 1]?.[0] ?? to) - at, 3 * STEP, to - at) / 1000])
}
const sum = list => list.reduce((a, b) => a + b, 0)
const used = (machine, period) => {
  const points = pointsOf(machine), [from, to] = spanOf(period)
  const last = moment => points.findLast(([at]) => at < moment)[1]
  return last(to) - last(from)
}
const highestDay = (list, period) => {
  const days = []
  for (let date = period.from; date < period.to; date += DAY) days.push(sum(list.map(m => used(m, { from: date, to: date + DAY }))))
  return Math.max(...days)
}
const timeWhere = (machine, period, is) => sum(held(machine, period).filter(([value]) => is(value)).map(([, seconds]) => seconds))
const rises = (machine, period) => {
  const points = within(machine, period)
  return points.filter(([at, value], i) => i && value >= LIMIT && points[i - 1][1] < LIMIT && at - points[i - 1][0] <= 3 * STEP).length
}
const changes = (machine, period) => {
  const points = within(machine, period)
  return points.filter(([, value], i) => i && value !== points[i - 1][1]).length
}

let session
async function call(method, path, body) {
  for (;;) {
    const response = await session(method, `${base}/api/v1/organizations/${organization}/reports${path}`, body)
    const text = await response.text()
    if (response.status === 429) {
      await delay(1000 * Number(response.headers.get("retry-after") ?? 5))
      continue
    }
    if (!response.ok) throw new Error(`${method} ${path || "reports"}: ${response.status} ${text.slice(0, 500)}`)
    return text ? JSON.parse(text).data : null
  }
}
/** Makes a report of a period and waits for its figures. */
async function reported(definition, period) {
  const started = Date.now()
  const { report, draft } = await call("POST", "", { definition: { timezone: ZONE, ...definition, title: `Report check: ${definition.title}` }, starts_on: written(period.from), ends_on: written(period.to - DAY) })
  let open = draft, first = null
  while (["queued", "running"].includes(open.calculation.status)) {
    assert.ok(Date.now() - started < 20 * 60_000, "The figures took more than twenty minutes.")
    if (first === null && open.calculation.done > 0) first = Date.now() - started
    await delay(250)
    open = await call("GET", `/${report.uuid}/editions/${draft.uuid}`)
  }
  const took = Date.now() - started
  assert.equal(open.calculation.status, "ready")
  return { report, open, took, first: first ?? took, page: id => open.content.pages.find(page => page.id === id) }
}

/** Issues a report as it was looked at. Its document stays the same, and so does its PDF. */
async function issue({ report, open }) {
  const edition = `/${report.uuid}/editions/${open.uuid}`
  assert.deepEqual(open.blocks, [], "The report cannot be issued.")
  const { draft: issued } = await call("POST", `${edition}/issue`, { revision: open.revision, calculation_uuid: open.calculation.uuid, accept: open.warnings.map(warning => warning.code) })
  assert.equal(issued.state, "issued")
  assert.deepEqual(issued.content.pages, open.content.pages.filter(page => issued.content.pages.some(({ id }) => id === page.id)))
  const files = []
  for (let i = 0; i < 2; i++) {
    const response = await session("GET", `${base}/api/v1/organizations/${organization}/reports${edition}/pdf`)
    assert.equal(response.status, 200)
    files.push(Buffer.from(await response.arrayBuffer()))
  }
  assert.ok(files[0].subarray(0, 5).equals(Buffer.from("%PDF-")) && files[0].equals(files[1]), "The PDF is not the same twice.")
  const kept = arg("keep")
  if (kept) writeFileSync(join(kept, `${report.title.replace(/\W+/g, "-").toLowerCase()}.pdf`), files[0])
}

let failures = 0, compared = 0
/** A value keeps two decimals. */
function same(what, got, want, off = 0.0051) {
  compared++
  const right = want === null ? got === null : typeof got === "number" && Math.abs(got - want) <= Math.max(off, Math.abs(want) * 1e-6)
  if (!right) {
    failures++
    console.error(`FAIL ${what}: ${got}, expected ${want}`)
  }
}
const readings = list => list.map(machine => ({ device_uuid: uuid(machine.key), parameter_uuid: machine.reading }))
const groups = [["g1", "North hall", 0, 4], ["g2", "South hall", 4, 7], ["g3", "Offices", 7, 10]].map(([id, name, from, to]) => ({ id, name, of: meters.slice(from, to) }))
const energy = { id: "energy", name: "Energy", readings: readings(meters), price: { amount: 0.2, currency: "EUR" } }
const air = { id: "air", name: "Air temperature", readings: readings(stores), limit: { value: LIMIT, set_by: "person" } }
const running = { id: "running", name: "Running", readings: readings([compressor]) }
const shown = groups.map(({ id, name, of }) => ({ id, name, device_uuids: of.map(m => uuid(m.key)) }))

async function check() {
  const both = [MONTH, BEFORE]
  const pair = (what, figure, right, off) => both.forEach((period, i) => same(`${what}, ${i ? "month before" : "month"}`, i ? figure.compared_value : figure.value, right(period), off))

  const month = await reported({
    title: "a month of meters", period: { unit: "month" }, measures: [energy], groups: shown,
    targets: [{ measure: "energy", figure: "total", group: null, value: 40000, better: "lower", for: "month" }],
    pages: [
      { id: "all", component: "figures", items: ["total", "cost", "highest_bucket"].map(figure => ({ measure: "energy", figure })) },
      { id: "groups", component: "comparison", rows: "groups", combined: true, columns: [{ measure: "energy", figure: "total" }] },
      { id: "shares", component: "comparison", rows: "devices", combined: true, draw: "doughnut", columns: [{ measure: "energy", figure: "total" }] },
      { id: "days", component: "trend", measure: "energy", series: [{ device: uuid("meter 3") }], bucket: "1d", compared: true },
      { id: "about", component: "about" },
    ],
  }, MONTH)
  const all = period => sum(meters.map(m => used(m, period)))
  const [total, cost, highest] = month.page("all").figures
  pair("use of ten meters", total, all)
  pair("its cost", cost, period => all(period) * 0.2)
  pair("its highest day", highest, period => highestDay(meters, period))
  same("over or under the target", total.target.value, 40000)
  const table = month.page("groups").comparison
  for (const { name, of } of groups) {
    const row = table.rows.find(row => row.name === name)
    pair(`use of ${name}`, row.cells[0], period => sum(of.map(m => used(m, period))))
    for (const device of row.devices) pair(`use of ${device.name}`, device.cells[0], period => used(meters.find(m => m.name === device.name), period))
  }
  pair("all groups together", table.combined.cells[0], all)
  const trend = month.page("days").trend
  same("days in the trend", trend.series[0].points.length, (MONTH.to - MONTH.from) / DAY)
  same("silent days in the trend", trend.series[0].points.filter(([, value]) => value === null).length, 4)
  assert.ok(month.page("about").notes.some(note => note.code === "low_coverage" && note.message.includes(meters[2].name)), "The silent meter is not named on the last page.")
  compared++

  const cold = await reported({
    title: "two cold stores", period: { unit: "month" }, measures: [air],
    pages: [
      { id: "all", component: "figures", items: ["average", "time_above", "times_above", "highest"].map(figure => ({ measure: "air", figure })) },
      { id: "each", component: "times", measure: "air", figure: "time_above", rows: "devices", when: true },
      { id: "about", component: "about" },
    ],
  }, MONTH)
  const warm = value => value >= LIMIT
  const [average, above, times, peak] = cold.page("all").figures
  // Half of the average comes from each store, however often each reported.
  pair("average temperature", average, period => sum(stores.map(s => sum(within(s, period).map(([, value]) => value)) / within(s, period).length)) / 2)
  pair("time above the limit", above, period => sum(stores.map(s => timeWhere(s, period, warm))), 1)
  pair("times above the limit", times, period => sum(stores.map(s => rises(s, period))))
  pair("highest temperature", peak, period => Math.max(...stores.flatMap(s => within(s, period).map(([, value]) => value))))
  for (const row of cold.page("each").times.rows) {
    const store = stores.find(s => s.name === row.name)
    pair(`time above the limit of ${row.name}`, row, period => timeWhere(store, period, warm), 1)
  }

  const week = await reported({
    title: "a week", period: { unit: "week" }, measures: [energy, running],
    pages: [
      { id: "all", component: "figures", items: [{ measure: "running", figure: "time_in:true" }, { measure: "running", figure: "changes" }, { measure: "energy", figure: "total" }, { measure: "energy", figure: "highest_bucket" }] },
      { id: "ran", component: "times", measure: "running", figure: "time_in:true", rows: "devices", when: true },
    ],
  }, WEEK)
  const weeks = [WEEK, { from: WEEK.from - 7 * DAY, to: WEEK.from }]
  const [ran, switched, use, day] = week.page("all").figures
  weeks.forEach((period, i) => {
    const value = figure => (i ? figure.compared_value : figure.value), when = i ? "week before" : "week"
    same(`time running, ${when}`, value(ran), timeWhere(compressor, period, v => v), 1)
    same(`changes, ${when}`, value(switched), changes(compressor, period))
    same(`use of ten meters, ${when}`, value(use), sum(meters.map(m => used(m, period))))
    same(`highest day, ${when}`, value(day), highestDay(meters, period))
  })
  for (const one of [month, cold, week]) await issue(one)
  for (const { report } of [month, cold, week]) await call("DELETE", `/${report.uuid}`)
  if (failures) throw new Error(`${failures} of ${compared} figures are not right.`)
  console.log(`PASS ${compared} figures of ${written(MONTH.from).slice(0, 7)}, ${written(BEFORE.from).slice(0, 7)} and the week from ${written(WEEK.from)}${WEEK.changes ? ", in which the clocks change" : ""}`)
  console.log(`calculated in ${[month, cold, week].map(({ took }) => (took / 1000).toFixed(1) + " s").join(", ")}`)
}

/** Readings of some devices over some days, written by the database: `n` counts from the start. */
function fill(keys, seconds, reading, value, from, to) {
  const { unit, label } = parameters.find(p => p.uuid === reading)
  return later(`insert into device_runtime.observations (event_uuid, organization_uuid, device_uuid, configuration_uuid, parameter_uuid, received_at, observed_at, reading)
    select gen_random_uuid(), '${organization}', device, configuration, '${reading}', at, at,
      jsonb_build_object('key', 'reading', 'unit', '${unit}', 'label', '${label}', 'value', ${value}, 'quality', 'good', 'data_type', 'number', 'historical', false, 'observed_at', at, 'received_at', at,
        'parameter_uuid', '${reading}', 'timestamp_source', 'source', 'manufacturer_serial', 'CHECK-0001', 'installation_uuid', '${uuid("installation")}', 'adapter_revision_uuid', '${uuid("revision")}')
    from (values ${keys.map(key => `('${uuid(key)}'::uuid, '${uuid(`${key} configuration`)}'::uuid)`)}) as of(device, configuration),
      generate_series(to_timestamp(${from / 1000}), to_timestamp(${to / 1000 - 1}), interval '${seconds} seconds') at, lateral (select extract(epoch from at) - ${START / 1000} as n) counted`)
}
/** Packs the days of a range, as the platform packs days older than two. */
const pack = (from, to) => sql(`set client_min_messages = warning; select count(compress_chunk(c, true)) from show_chunks('device_runtime.observations', newer_than => to_timestamp(${from / 1000 - 86400}), older_than => least(to_timestamp(${to / 1000 + 86400}), now() - interval '2 days')) c`)

/** Both the database's disk and this computer's, which Docker's disk file grows on. */
function roomLeft() {
  const free = text => Number(text.trim().split("\n").at(-1).split(/\s+/)[3]) / 1048576
  return Math.min(free(execFileSync("df", ["-Pk", homedir()], { encoding: "utf8" })), free(execFileSync("docker", ["exec", container, "df", "-Pk", "/var/lib/postgresql/data"], { encoding: "utf8" })))
}
const ROOM = 8

async function measure() {
  const many = Array.from({ length: 30 }, (_, i) => ({ name: `Report check load ${i + 1}`, key: `load ${i + 1}` }))
  const minute = { name: "Report check of every minute", key: "every minute" }
  const second = { name: "Report check of every second", key: "every second" }
  const monday = MONTH.to - 7 * DAY - ((new Date(MONTH.to).getUTCDay() + 6) % 7) * DAY
  const ownWeek = { from: monday, to: monday + 7 * DAY }
  if (!has("again")) {
    register([...many, minute, second])
    const started = Date.now()
    // Two days at a time, packed before the next, so the disk never holds much of it unpacked.
    for (let from = START; from < END; from += 2 * DAY) {
      if (roomLeft() < ROOM) {
        clean()
        throw new Error(`Less than ${ROOM} GB is free, so the measurement stopped and took its readings away.`)
      }
      const to = Math.min(from + 2 * DAY, END), ofSeconds = Math.max(from, midnight(ownWeek.from)), untilSeconds = Math.min(to, midnight(ownWeek.to))
      const temperature = "round((-21 + 4 * sin(n / 13750.0))::numeric, 2)", register = "round((n / 6000)::numeric, 3)"
      await Promise.all([
        fill(many.map(({ key }) => key), 300, ENERGY, register, from, to), fill(many.map(({ key }) => key), 300, AIR, temperature, from, to),
        fill([minute.key], 60, ENERGY, register, from, to), fill([minute.key], 60, AIR, temperature, from, to),
        ...(ofSeconds < untilSeconds ? [fill([second.key], 1, ENERGY, register, ofSeconds, untilSeconds), fill([second.key], 1, AIR, temperature, ofSeconds, untilSeconds)] : []),
      ])
      pack(from, to)
    }
    console.log(`readings written in ${Math.round((Date.now() - started) / 1000)} s; ${roomLeft().toFixed(0)} GB free`)
  }
  const report = (title, of, unit = "month") => {
    const rows = reading => of.map(({ key }) => ({ device_uuid: uuid(key), parameter_uuid: reading }))
    return {
      title, period: { unit }, measures: [{ ...energy, readings: rows(ENERGY) }, { ...air, readings: rows(AIR) }],
      pages: [
        { id: "all", component: "figures", items: [{ measure: "energy", figure: "total" }, { measure: "air", figure: "time_above" }] },
        { id: "each", component: "comparison", rows: "devices", combined: true, columns: [{ measure: "energy", figure: "total" }, { measure: "air", figure: "average" }] },
        { id: "days", component: "trend", measure: "energy" },
        { id: "line", component: "trend", measure: "air", series: [{ device: uuid(of[0].key) }] },
        { id: "about", component: "about" },
      ],
    }
  }
  let highest = 0, watching = true
  const watch = (async () => {
    while (watching) {
      const used = execFileSync("docker", ["exec", worker, "cat", "/sys/fs/cgroup/memory.current"], { encoding: "utf8" })
      highest = Math.max(highest, Number(used))
      await delay(500)
    }
  })()
  const runs = [
    ["a month of one device, a reading a minute", [minute]], ["a month of ten devices, a reading every five minutes", many.slice(0, 10)],
    ["a month of thirty devices, a reading every five minutes", many], ["a week of one device, a reading a second", [second], "week", ownWeek],
  ]
  for (const [title, of, unit, period = MONTH] of runs) {
    highest = 0
    const result = await reported(report(title, of, unit), period)
    const problems = result.page("each").comparison.rows.flatMap(row => row.cells).filter(cell => cell?.problem).map(cell => cell.problem.code)
    console.log(`${title}: ${result.open.calculation.of} questions in ${(result.took / 1000).toFixed(1)} s, first after ${(result.first / 1000).toFixed(1)} s; the worker held at most ${Math.round(highest / 1048576)} MB${problems.length ? `; without figures: ${problems}` : ""}`)
    await call("DELETE", `/${result.report.uuid}`)
  }
  watching = false
  await watch
}

const scheduler = arg("scheduler", "iot-os-dev-scheduler-1")
const docker = (...args) => execFileSync("docker", args, { encoding: "utf8" })
/** How many emails the local mailbox has with a title in the subject. */
async function emails(title) {
  const response = await fetch(`${arg("mailpit", "http://localhost:8026")}/api/v1/search?limit=1&query=${encodeURIComponent(`subject:"${title}"`)}`)
  return (await response.json()).messages_count
}
/** Lets the schedule of each report be due from an earlier period on. */
const due = (title, unit, day, first, last) => sql(`insert into public.report_schedules (report_id, day, at_time, timezone, owner_id, next_starts_on, next_ends_on, next_run_at, created_at, updated_at)
  select id, '${day}', '00:00', '${ZONE}', created_by, '${first}', '${last}', now(), now(), now() from public.reports where title like 'Report check: ${title}%'`)
const waiting = title => Number(sql(`select count(*) from public.report_schedules s join public.reports r on r.id = s.report_id where r.title like 'Report check: ${title}%' and s.next_run_at <= now()`))
const untold = title => Number(sql(`select count(*) from public.report_editions e join public.reports r on r.id = e.report_id where r.title like 'Report check: ${title}%' and e.prepared_by_schedule and e.told_at is null`))
const until = async (what, ready, minutes = 15) => {
  for (const started = Date.now(); !(await ready()); await delay(1000)) assert.ok(Date.now() - started < minutes * 60_000, `${what} took more than ${minutes} minutes.`)
}

async function schedule() {
  const mark = Date.now().toString(36)
  const definition = (title, period) => ({ title, period, measures: [energy], pages: [
    { id: "total", component: "figures", items: [{ measure: "energy", figure: "total" }] }, { id: "days", component: "trend", measure: "energy" }, { id: "alerts", component: "alerts" }] })
  // Ten daily reports that miss five days each, while what prepares them is killed again and again.
  const missed = `missed ${mark}`, ago = back => written(Date.UTC(today.year, today.month - 1, today.day - back))
  for (let i = 0; i < 10; i++) await reported(definition(`${missed} ${i}`, { unit: "day" }), { from: MONTH.from, to: MONTH.from + DAY })
  due(missed, "day", "every_day", ago(5), ago(5))
  let kills = 0
  await until("The missed days", async () => {
    if (kills < 6) {
      // Within the seconds in which a run of the task or a calculation is under way.
      await delay(1500 + 1700 * kills)
      docker("kill", kills % 2 ? worker : scheduler)
      docker("start", kills++ % 2 ? worker : scheduler)
    }
    return kills >= 6 && !waiting(missed) && !untold(missed)
  })
  const [editions, once] = sql(`select count(*) || ' ' || count(distinct (e.report_id, e.starts_on)) from public.report_editions e join public.reports r on r.id = e.report_id
    where r.title like 'Report check: ${missed}%' and e.prepared_by_schedule`).split(" ").map(Number)
  const unread = Number(sql(`select count(*) from public.report_editions e join public.reports r on r.id = e.report_id join public.report_calculations c on c.id = e.calculation_id where r.title like 'Report check: ${missed}%' and c.status <> 'ready'`))
  assert.deepEqual({ editions, once, unread }, { editions: 50, once: 50, unread: 0 })
  console.log(`PASS ten daily reports missed five days each, and ${kills} kills later each day has one draft with its figures`)

  // Fifty monthly reports that are due in the same minute.
  const together = `together ${mark}`
  for (let i = 0; i < 50; i++) await call("POST", "", { definition: { ...definition(`Report check: ${together} ${i}.`, { unit: "month" }), timezone: ZONE }, starts_on: written(BEFORE.from), ends_on: written(BEFORE.to - DAY) })
  await until("The months before", () => sql(`select count(*) from public.report_calculations where status in ('queued', 'running')`) === "0")
  due(together, "month", "first_day", written(MONTH.from), written(MONTH.to - DAY))
  const started = Date.now()
  await until("Preparing", () => !waiting(together))
  const prepared = Date.now()
  await until("Reading the figures", () => !untold(together))
  const read = Date.now()
  for (let i = 0; i < 50; i++) assert.equal(await emails(`${together} ${i}.`), 1, `Report ${i} has another number of emails than one.`)
  console.log(`PASS fifty reports of ten meters, due together: drafts after ${((prepared - started) / 1000).toFixed(0)} s, all figures and one email each ${((read - prepared) / 1000).toFixed(0)} s later`)
  sql(`delete from public.reports where title like 'Report check: ${missed}%' or title like 'Report check: ${together}%'`)
}

/** The emails of the local mailbox with a text in the subject, as `address: subject`. */
async function mailbox(text) {
  const response = await fetch(`${arg("mailpit", "http://localhost:8026")}/api/v1/search?limit=500&query=${encodeURIComponent(`subject:"${text}"`)}`)
  return (await response.json()).messages.map(({ To, Subject }) => `${To[0].Address}: ${Subject}`)
}

async function send() {
  const mark = Date.now().toString(36), email = arg("email", "shared.operator@example.test")
  const [allowed, me] = sql(`select (select report_email_outside from public.organizations where uuid = '${organization}'), (select id from public.users where email = ${quoted(email)})`).split("|")
  const allow = outside => sql(`update public.organizations set report_email_outside = '${outside}' where uuid = '${organization}'`)
  const about = (title, of) => ({ title: `${title} ${mark}`, period: { unit: "month", comparison: "none" }, measures: [{ ...energy, readings: readings(of) }], pages: [{ id: "total", component: "figures", items: [{ measure: "energy", figure: "total" }] }] })
  const people = Array.from({ length: 40 }, (_, i) => ({ email: `reader.${i}.${mark}@example.com` }))
  allow(true)
  try {
    const sent = await reported(about("sent", meters.slice(0, 2)), BEFORE)
    await issue(sent)
    await call("PUT", `/${sent.report.uuid}/recipients`, { recipients: [{ user_id: Number(me) }, ...people] })
    const deliveries = `/${sent.report.uuid}/editions/${sent.open.uuid}/deliveries`
    await call("POST", deliveries)
    const done = async () => (await call("GET", deliveries)).deliveries.filter(({ status }) => status !== "queued").length
    await until("The first emails", async () => (await done()) >= 5, 2)
    docker("kill", worker)
    docker("start", worker)
    await until("Sending", async () => (await done()) === 41, 5)
    await call("POST", deliveries)
    await delay(3000)
    const results = (await call("GET", deliveries)).deliveries, got = await mailbox(`sent ${mark}`)
    assert.equal(new Set(got).size, got.length, "Somebody has the same email twice.")
    for (const one of results) {
      const has = got.some(text => text.startsWith(`${one.user ? email : one.email}:`))
      assert.ok(one.status === "sent" ? has : one.status === "uncertain", `${one.email ?? email} is ${one.status}, and ${has ? "has" : "does not have"} the email.`)
    }
    const uncertain = results.filter(({ status }) => status === "uncertain").length
    console.log(`PASS an edition sent to 41 people while the worker was killed, then sent again: ${got.length} emails, no two to one person, ${uncertain} shown as uncertain`)

    // By itself, the month after. A schedule that is saved now would begin with the next that ends.
    const alone = report => {
      sql(`update public.report_schedules set next_starts_on = '${written(MONTH.from)}', next_ends_on = '${written(MONTH.to - DAY)}', next_run_at = now() where report_id = (select id from public.reports where uuid = '${report.uuid}')`)
    }
    const edition = async report => (await call("GET", `/${report.uuid}`)).editions.find(one => one.starts_on === written(MONTH.from))
    await call("PUT", `/${sent.report.uuid}/recipients`, { recipients: [{ user_id: Number(me) }, ...people.slice(0, 2)] })
    await call("PUT", `/${sent.report.uuid}/schedule`, { day: "first_day", at_time: "08:00", automatic: true })
    // And one that waits: its meter was silent for four days.
    const waits = await reported(about("waits", [meters[2]]), BEFORE)
    await issue(waits)
    await call("PUT", `/${waits.report.uuid}/recipients`, { recipients: people.slice(0, 2) })
    await call("PUT", `/${waits.report.uuid}/schedule`, { day: "first_day", at_time: "08:00", automatic: true })
    alone(waits.report)
    alone(sent.report)
    await until("Sending by itself", async () => (await edition(sent.report))?.state === "issued", 5)
    const itself = await edition(sent.report)
    const answered = async () => (await call("GET", `/${sent.report.uuid}/editions/${itself.uuid}/deliveries`)).deliveries
    await until("Its emails", async () => (await answered()).every(({ status }) => status === "sent"), 3)
    assert.equal((await answered()).length, 3)
    assert.equal(itself.automatic, true)
    const { content } = await call("GET", `/${sent.report.uuid}/editions/${itself.uuid}`)
    assert.ok(content.pages.at(-1).notes.some(({ code }) => code === "issued_automatically"), "Its last page does not say that nobody reviewed it.")
    const month = (await mailbox(`sent ${mark}`)).filter(text => !got.includes(text))
    assert.equal(month.length, 3, `It has other emails than three: ${month.join(", ")}`)
    console.log("PASS a report sent by itself: three emails, and its last page says that nobody reviewed it")

    await until("Deciding", async () => (await edition(waits.report))?.held, 5)
    const { held, state } = await edition(waits.report)
    assert.deepEqual([state, held.code], ["draft", "low_coverage"])
    assert.ok(held.message.includes(meters[2].name), held.message)
    await until("Its notice", async () => (await mailbox(`waits ${mark}`)).length > 0, 3)
    await delay(3000)
    const told = await mailbox(`waits ${mark}`)
    assert.ok(told.length === 1 && told[0].startsWith(`${email}:`), `Other people were told: ${told.join(", ")}`)
    console.log(`PASS a report that waits: “${held.message}” Its owner was told once, and nobody else`)
  } finally {
    allow(allowed)
    sql(`delete from public.reports where title like 'Report check: %${mark}'`)
  }
}

if (has("clean")) {
  clean()
  console.log("the devices, readings and reports of this check are gone")
} else {
  if (has("prepare")) await prepare()
  session = await portalSession(base, { email: arg("email", "shared.operator@example.test"), password: process.env.SEED_PASSWORD ?? "password" })
  await (has("measure") ? measure() : has("schedule") ? schedule() : has("send") ? send() : check())
}
