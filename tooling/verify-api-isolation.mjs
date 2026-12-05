#!/usr/bin/env node
// The leak test (spec 041, T038, SC-006): two people in different organizations ask,
// many times over, for each other's data, and none of it may be answered. It runs
// against whichever build of the API the stack serves.
//
//   node tooling/verify-api-isolation.mjs [--requests 10000] [--concurrency 8]
//     [--api http://localhost:8001] [--origin http://localhost:5173]
//     [--people acme.member@example.test,northstar.member@example.test]
//     [--save targets.json] [--targets targets.json]
//
// The people are seeded ones (apps/api/database/seeders/OrganizationSeeder.php); their
// password is API_ISOLATION_PASSWORD, or the seeded one. Each one's devices and
// dashboards are read the way the portal reads them; at most 250 devices of each
// organization are asked for, spread over its list. A build that does not list
// dashboards yet (the Go build answers 501 until it ports the list) takes them from
// --targets, a file an earlier run on the PHP build wrote with --save.
//
// A request is answered when it is for the other person's data and comes back 2xx, or
// when any answer carries one of the other person's device or dashboard UUIDs that the
// request itself did not name. It exits 1 on any answer, on any server error other
// than 501, or when fewer requests than asked were sent.

import { readFileSync, writeFileSync } from "node:fs"

const options = {
  requests: 10000,
  concurrency: 8,
  api: "http://localhost:8001",
  origin: "http://localhost:5173",
  people: "acme.member@example.test,northstar.member@example.test",
  save: null,
  targets: null,
}
for (let i = 2; i < process.argv.length; i += 2) {
  const name = process.argv[i].replace(/^--/, "")
  if (!(name in options) || process.argv[i + 1] === undefined) {
    console.error(`unknown or incomplete option ${process.argv[i]}`)
    process.exit(2)
  }
  options[name] = ["requests", "concurrency"].includes(name) ? Number(process.argv[i + 1]) : process.argv[i + 1]
}
const password = process.env.API_ISOLATION_PASSWORD ?? "password"
const UUID = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gi

// A browser on the portal's page: cookies kept, the anti-forgery token sent back.
function browser() {
  const jar = new Map()
  const send = async (method, path, body) => {
    const headers = { Accept: "application/json", Origin: options.origin, Referer: `${options.origin}/` }
    const token = jar.get("XSRF-TOKEN")
    if (token) headers["X-XSRF-TOKEN"] = decodeURIComponent(token)
    if (body !== undefined) headers["Content-Type"] = "application/json"
    if (jar.size) headers.Cookie = [...jar].map(([k, v]) => `${k}=${v}`).join("; ")
    const response = await fetch(options.api + path, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      redirect: "manual",
    })
    for (const cookie of response.headers.getSetCookie()) {
      const [pair] = cookie.split(";")
      const at = pair.indexOf("=")
      jar.set(pair.slice(0, at).trim(), pair.slice(at + 1).trim())
    }
    return { status: response.status, text: await response.text() }
  }
  return { send }
}

async function signIn(email) {
  const person = browser()
  await person.send("GET", "/sanctum/csrf-cookie")
  const login = await person.send("POST", "/api/v1/auth/login", { email, password })
  if (login.status !== 200) throw new Error(`${email} could not sign in: ${login.status} ${login.text.slice(0, 200)}`)
  const me = await person.send("GET", "/api/v1/me")
  if (me.status !== 200) throw new Error(`${email}: /api/v1/me answered ${me.status}`)
  const organizations = JSON.parse(me.text).data.organizations.map((organization) => organization.uuid)
  return { email, send: person.send, organizations, devices: new Map(), dashboards: new Map(), unlisted: [] }
}

// Each organization's devices, and its dashboards where this build lists them.
async function collect(person) {
  for (const organization of person.organizations) {
    const devices = []
    for (let page = 1; page <= 20; page++) {
      const answer = await person.send("GET", `/api/v1/organizations/${organization}/devices?per_page=100&page=${page}`)
      if (answer.status !== 200) throw new Error(`${person.email}: the device list answered ${answer.status}`)
      const body = JSON.parse(answer.text)
      devices.push(...body.data.map((device) => device.uuid))
      if (page >= (body.meta?.last_page ?? 1)) break
    }
    person.devices.set(organization, devices)
    const listed = await person.send("GET", `/api/v1/organizations/${organization}/dashboards?archived=include`)
    if (listed.status === 200) {
      person.dashboards.set(organization, JSON.parse(listed.text).data.map((dashboard) => dashboard.uuid))
    } else if (listed.status === 501) {
      person.unlisted.push(organization)
    } else {
      throw new Error(`${person.email}: the dashboard list answered ${listed.status}`)
    }
  }
}

const emails = options.people.split(",")
if (emails.length !== 2) throw new Error("--people names two people")
const people = []
for (const email of emails) {
  const person = await signIn(email)
  await collect(person)
  people.push(person)
}
const [a, b] = people
const shared = a.organizations.filter((organization) => b.organizations.includes(organization))
if (shared.length) throw new Error(`the two people share an organization (${shared.join(", ")}): pick two who do not`)

if (options.targets) {
  const kept = JSON.parse(readFileSync(options.targets, "utf8"))
  for (const person of people) {
    for (const organization of person.unlisted) {
      const dashboards = kept[person.email]?.dashboards?.[organization]
      if (!dashboards) throw new Error(`${options.targets} has no dashboards of ${organization} for ${person.email}`)
      person.dashboards.set(organization, dashboards)
    }
    person.unlisted = []
  }
}
for (const person of people) {
  if (person.unlisted.length) {
    throw new Error(`this build does not list ${person.email}'s dashboards: pass --targets from a run on the PHP build`)
  }
}
if (options.save) {
  const kept = Object.fromEntries(people.map((person) => [person.email, { dashboards: Object.fromEntries(person.dashboards) }]))
  writeFileSync(options.save, JSON.stringify(kept, null, 2) + "\n")
}

// The requests one person makes for the other's data: through the other's
// organization, and through their own with the other's device or dashboard.
function asks(attacker, victim) {
  const own = attacker.organizations[0]
  const list = []
  for (const organization of victim.organizations) {
    list.push({ path: `/api/v1/organizations/${organization}/devices`, theirs: true })
    list.push({ path: `/api/v1/organizations/${organization}/devices?per_page=100&sort=-last_seen_at`, theirs: true })
    list.push({ path: `/api/v1/organizations/${organization}/dashboards`, theirs: true })
    for (const device of sample(victim.devices.get(organization), 250)) {
      for (const named of [device, device.toUpperCase()]) {
        list.push({ path: `/api/v1/organizations/${organization}/devices/${named}/measurements/latest`, theirs: true })
        list.push({ path: `/api/v1/organizations/${own}/devices/${named}/measurements/latest`, theirs: true })
      }
      list.push({ path: `/api/v1/organizations/${own}/devices?search=${device}`, theirs: false })
    }
    for (const dashboard of victim.dashboards.get(organization)) {
      for (const named of [dashboard, dashboard.toUpperCase()]) {
        list.push({ path: `/api/v1/organizations/${organization}/dashboards/${named}`, theirs: true })
        list.push({ path: `/api/v1/organizations/${own}/dashboards/${named}`, theirs: true })
      }
    }
  }
  return list.map((ask) => ({ ...ask, attacker, victim }))
}
// At most so many of a list, spread evenly over it.
function sample(list, most) {
  if (list.length <= most) return list
  return Array.from({ length: most }, (_, i) => list[Math.floor((i * list.length) / most)])
}
// Both directions in turn, so a short run still asks each way as often.
const ab = asks(a, b),
  ba = asks(b, a)
const templates = []
for (let i = 0; i < Math.max(ab.length, ba.length); i++) {
  if (i < ab.length) templates.push(ab[i])
  if (i < ba.length) templates.push(ba[i])
}
if (options.requests < templates.length) {
  console.log(`${templates.length} kinds of request: sending each once, more than the ${options.requests} asked`)
  options.requests = templates.length
}
const secrets = new Map(
  people.map((person) => [
    person,
    new Set([...person.devices.values(), ...person.dashboards.values()].flat().map((uuid) => uuid.toLowerCase())),
  ]),
)

const result = { sent: 0, answered: [], statuses: {}, serverErrors: [] }
let next = 0
async function worker() {
  while (next < options.requests) {
    const ask = templates[next++ % templates.length]
    const answer = await ask.attacker.send("GET", ask.path)
    result.sent++
    result.statuses[answer.status] = (result.statuses[answer.status] ?? 0) + 1
    if (answer.status >= 500 && answer.status !== 501) result.serverErrors.push(`${answer.status} ${ask.path}`)
    const named = new Set((ask.path.match(UUID) ?? []).map((uuid) => uuid.toLowerCase()))
    const carried = (answer.text.match(UUID) ?? []).map((uuid) => uuid.toLowerCase())
    const leaked = carried.filter((uuid) => secrets.get(ask.victim).has(uuid) && !named.has(uuid))
    if ((ask.theirs && answer.status >= 200 && answer.status < 300) || leaked.length) {
      result.answered.push(`${answer.status} ${ask.attacker.email} ${ask.path}${leaked.length ? ` carried ${leaked[0]}` : ""}`)
    }
  }
}
const started = performance.now()
await Promise.all(Array.from({ length: options.concurrency }, worker))
const seconds = (performance.now() - started) / 1000

const build = await fetch(`${options.api}/health/build`)
  .then((response) => response.json())
  .then((body) => body.implementation)
  .catch(() => "unknown")
console.log(`build: ${build}`)
for (const person of people) {
  const devices = [...person.devices.values()].flat().length
  const dashboards = [...person.dashboards.values()].flat().length
  console.log(`${person.email}: ${person.organizations.length} organization(s), ${devices} devices, ${dashboards} dashboards`)
}
console.log(`${templates.length} kinds of request, ${result.sent} sent in ${seconds.toFixed(1)} s`)
console.log(`statuses: ${Object.entries(result.statuses).map(([status, count]) => `${status} ×${count}`).join(", ")}`)
console.log(`answered: ${result.answered.length} of ${result.sent}`)
for (const line of result.answered.slice(0, 20)) console.log(`  ${line}`)
for (const line of result.serverErrors.slice(0, 20)) console.log(`  server error: ${line}`)
if (result.answered.length || result.serverErrors.length || result.sent < options.requests) process.exit(1)
