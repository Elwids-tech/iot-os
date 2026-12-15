#!/usr/bin/env node
// The carried-over data check on a stack (spec 041, T085, SC-008): what one build of
// the API wrote still works after a claim hands the database to the other build, in
// both directions. Every row of the carried-over data table in
// specs/041-laravel-go-api/data-model.md is reported: checked, or named with the
// reason it is not checked here. CI crosses every row without a stack
// (apps/api-go/tests/feature/carry_over_test.go, `Test_carry_over`).
//
// Run it once on each build, claiming in between:
//
//   rtk ./taskw devices:up                                 # the PHP build
//   node tooling/verify-api-carry-over.mjs                 # PHP writes
//   IOT_API_BUILD=go rtk ./taskw devices:up                # the claim for Go
//   node tooling/verify-api-carry-over.mjs                 # Go reads PHP's, then writes
//   rtk ./taskw devices:up                                 # the claim back for PHP
//   node tooling/verify-api-carry-over.mjs --finish        # PHP reads Go's, then tidies up
//
// Options: [--state .local/api-carry-over.json] [--api http://localhost:8001]
//   [--origin http://localhost:5173] [--mailpit http://127.0.0.1:8025]
//   [--person acme.member@example.test] [--manager shared.operator@example.test]
//   [--admin super-admin@example.test] [--admin-state .local/api-carry-over-admin.json]
//   [--organization acme-manufacturing] [--finish]
//
// The people are seeded (apps/api/database/seeders); their password is
// API_CARRY_OVER_PASSWORD, or the seeded one. The person's password is replaced by a
// random one each run and set back with --finish, along with their two-step sign-in,
// the passkeys, applications and agent connection the runs made. A passkey needs PHP on
// this machine (tooling/api-go/passkey-authenticator.php). The administrator must have
// two-step sign-in: --admin-state is a JSON file with recovery codes for the run,
// {"codes": ["…"]}, and API_CARRY_OVER_ADMIN_PASSWORD their password when it is not the
// seeded one. Turn agent access on for the organization to check that row. It exits 1 when a check
// fails, and 2 when it cannot run (a build that does not own its database, a run on the
// build that wrote, a missing person).

import { execFileSync } from "node:child_process"
import { createHash, createHmac, randomBytes } from "node:crypto"
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs"
import { dirname, join } from "node:path"
import { fileURLToPath } from "node:url"

const root = join(dirname(fileURLToPath(import.meta.url)), "..")
const options = {
  state: join(root, ".local", "api-carry-over.json"),
  api: "http://localhost:8001",
  origin: "http://localhost:5173",
  mailpit: "http://127.0.0.1:8025",
  person: "acme.member@example.test",
  manager: "shared.operator@example.test",
  admin: "super-admin@example.test",
  "admin-state": join(root, ".local", "api-carry-over-admin.json"),
  organization: "acme-manufacturing",
  finish: false,
}
for (let i = 2; i < process.argv.length; i++) {
  const name = process.argv[i].replace(/^--/, "")
  if (name === "finish") {
    options.finish = true
    continue
  }
  if (!(name in options) || process.argv[i + 1] === undefined) {
    console.error(`unknown or incomplete option ${process.argv[i]}`)
    process.exit(2)
  }
  options[name] = process.argv[++i]
}
const seeded = process.env.API_CARRY_OVER_PASSWORD ?? "password"

// The carried-over data table's rows, as data-model.md names them.
const ROWS = {
  password: "`users.password`",
  encrypted: "`encrypted` columns",
  twoStep: "`users.two_factor_secret`, `two_factor_recovery_codes`",
  passkeys: "`passkeys`",
  tokens: "`personal_access_tokens`",
  oauth: "`oauth_*` tables and signing keys",
  roles: "`model_has_roles`, `model_has_permissions`, `roles`, `permissions`",
  activity: "`activity_log`",
  billing: "Billing tables",
  sessions: "Sessions, kept sign-ins, cache, queued jobs",
}

// A browser on the portal's page: cookies kept, the anti-forgery token sent back.
function browser(jar = new Map()) {
  const send = async (method, path, body, headers = {}) => {
    const answer = await once(method, path, body, headers)
    // The run signs one person in more often than the sign-in limit allows.
    if (answer.status !== 429) return answer
    await new Promise((resolve) => setTimeout(resolve, (Number(answer.retryAfter) || 60) * 1000 + 1000))
    return once(method, path, body, headers)
  }
  const once = async (method, path, body, headers) => {
    const sent = { Accept: "application/json", Origin: options.origin, Referer: `${options.origin}/`, ...headers }
    const token = jar.get("XSRF-TOKEN")
    if (token) sent["X-XSRF-TOKEN"] = decodeURIComponent(token)
    const form = body instanceof URLSearchParams
    if (body !== undefined) sent["Content-Type"] = form ? "application/x-www-form-urlencoded" : "application/json"
    if (jar.size) sent.Cookie = [...jar].map(([k, v]) => `${k}=${v}`).join("; ")
    const response = await fetch(options.api + path, {
      method,
      headers: sent,
      body: body === undefined ? undefined : form ? body.toString() : JSON.stringify(body),
      redirect: "manual",
    })
    for (const cookie of response.headers.getSetCookie()) {
      const [pair] = cookie.split(";")
      const at = pair.indexOf("=")
      jar.set(pair.slice(0, at).trim(), pair.slice(at + 1).trim())
    }
    const text = await response.text()
    let json = null
    try {
      json = JSON.parse(text)
    } catch {}
    return { status: response.status, text, json, location: response.headers.get("location"), retryAfter: response.headers.get("retry-after") }
  }
  return { send, jar }
}

function expect(res, status, what) {
  if (res.status !== status) throw new Error(`${what}: ${res.status} ${res.text.slice(0, 300)}`)
  return res
}

// The authenticator app's code for a base32 secret.
function totp(secret, at = Date.now()) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
  let bits = ""
  for (const c of secret.replace(/[\s=]/g, "").toUpperCase()) bits += alphabet.indexOf(c).toString(2).padStart(5, "0")
  const key = Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)))
  const counter = Buffer.alloc(8)
  counter.writeBigUInt64BE(BigInt(Math.floor(at / 30000)))
  const sum = createHmac("sha1", key).update(counter).digest()
  const offset = sum[19] & 0x0f
  return String((sum.readUInt32BE(offset) & 0x7fffffff) % 1_000_000).padStart(6, "0")
}

// Signs a person in with their password, and the second step when they have one.
async function signIn(email, password, secondStep) {
  const person = browser()
  await person.send("GET", "/sanctum/csrf-cookie")
  const answered = await person.send("POST", "/api/v1/auth/login", { email, password })
  // 202: the password is right and the second step is owed.
  expect(answered, answered.status === 202 ? 202 : 200, `${email}'s password`)
  if (answered.status === 202) {
    if (!secondStep) throw new Error(`${email} has two-step sign-in, and this run has no code for it`)
    expect(await person.send("POST", "/api/v1/auth/two-step", secondStep), 200, `${email}'s second step`)
  }
  expect(await person.send("GET", "/api/v1/me"), 200, `${email} signed in`)
  return person
}

async function confirmPassword(person, password) {
  expect(await person.send("POST", "/api/v1/auth/confirm-password", { password }), 204, "confirming the password")
}

// The token of the reset mail just sent to someone, as the stack's Mailpit holds it. Other
// mail may arrive after it: turning two-step sign-in off sends a notice.
async function resetToken(to, after) {
  for (let tries = 0; tries < 20; tries++) {
    const search = await fetch(`${options.mailpit}/api/v1/search?query=${encodeURIComponent(`to:"${to}"`)}&limit=5`)
    if (!search.ok) throw new Error(`Mailpit answered ${search.status} at ${options.mailpit}`)
    for (const message of (await search.json()).messages ?? []) {
      if (Date.parse(message.Created) < after) continue
      const { Text } = await (await fetch(`${options.mailpit}/api/v1/message/${message.ID}`)).json()
      const token = Text.match(/token=([A-Za-z0-9]+)/)?.[1]
      if (token) return token
    }
    await new Promise((resolve) => setTimeout(resolve, 500))
  }
  throw new Error(`no reset mail to ${to} reached Mailpit`)
}

// Sets a person's password through the reset mail, as a person who forgot it does.
async function resetPassword(email, password) {
  const guest = browser()
  await guest.send("GET", "/sanctum/csrf-cookie")
  const asked = Date.now() - 1000
  expect(await guest.send("POST", "/api/v1/auth/forgot-password", { email }), 200, "asking for a reset mail")
  const token = await resetToken(email, asked)
  expect(await guest.send("POST", "/api/v1/auth/reset-password", { token, email, password, password_confirmation: password }), 200, "resetting the password")
}

function passkey(args, env = {}) {
  return JSON.parse(
    execFileSync("php", [join(root, "tooling", "api-go", "passkey-authenticator.php"), ...args], {
      env: { ...process.env, ...env },
      encoding: "utf8",
    }),
  )
}

function hasPHP() {
  try {
    execFileSync("php", ["--version"], { stdio: "ignore" })
    return true
  } catch {
    return false
  }
}

const base64url = (buffer) => buffer.toString("base64url")

// What /api/v1/me says of a person's organizations and access: what the roles grant.
async function access(person) {
  const me = expect(await person.send("GET", "/api/v1/me"), 200, "/api/v1/me").json.data
  return JSON.stringify(
    (me.organizations ?? []).map((o) => ({ uuid: o.uuid, roles: o.roles ?? o.role ?? null, permissions: [...(o.permissions ?? [])].sort() })),
  )
}

// The writes: what this build leaves for the other one.

async function write(build, state) {
  const written = { build, at: new Date().toISOString(), rows: {} }
  const password = `Carry-${randomBytes(9).toString("base64url")}`
  await resetPassword(options.person, password)
  written.password = password
  written.rows.password = "the person's password, set through the reset mail"

  let person = await signIn(options.person, password, state.secondStep)
  written.cookies = Object.fromEntries(person.jar)
  written.access = await access(person)
  written.rows.roles = "the person's organizations and permissions"

  // Two-step sign-in, set up again so this build writes the secret and codes.
  await confirmPassword(person, password)
  if ((await person.send("POST", "/api/v1/me/two-step")).status === 409) {
    expect(await person.send("DELETE", "/api/v1/me/two-step"), 204, "turning two-step sign-in off")
  }
  const started = expect(await person.send("POST", "/api/v1/me/two-step"), 200, "setting up two-step sign-in").json
  const secret = (started.setup_key ?? started.data?.setup_key).replace(/\s/g, "")
  const confirmed = expect(await person.send("POST", "/api/v1/me/two-step/confirm", { code: totp(secret) }), 200, "confirming two-step sign-in").json
  written.twoStep = { secret, codes: confirmed.recovery_codes ?? confirmed.data?.recovery_codes }
  written.rows.twoStep = "an authenticator secret and recovery codes"

  if (hasPHP()) {
    const id = `carry-over-${build}-${Date.now()}`
    const optionsRes = expect(await person.send("GET", "/api/v1/me/passkeys/options"), 200, "passkey options").json
    const handle = Buffer.from(optionsRes.options.user.id, "base64url").toString()
    const credential = passkey(["register", JSON.stringify(optionsRes.options)], { PASSKEY_CREDENTIAL_ID: id })
    const added = expect(await person.send("POST", "/api/v1/me/passkeys", { name: `Carried over (${build})`, credential }), 201, "adding a passkey").json
    written.passkey = { id, handle, record: added.data.id }
    written.rows.passkeys = "a passkey"
  }

  // An application's token, issued by the organization's manager.
  const manager = await signIn(options.manager, seeded)
  const organization = await organizationUuid(manager)
  const devices = expect(await manager.send("GET", `/api/v1/organizations/${organization}/devices?per_page=1`), 200, "the organization's devices").json
  const device = (devices.data ?? [])[0]?.uuid
  if (device) {
    const apps = `/api/v1/organizations/${organization}/applications`
    const made = expect(
      await manager.send("POST", apps, { name: `Carried over (${build})`, abilities: ["devices:read"], device_uuids: [device] }),
      201,
      "making an application",
    ).json.data
    const issued = expect(
      await manager.send("POST", `${apps}/${made.uuid}/token`, { revision: made.revision, abilities: ["devices:read"], expires_in_days: 1 }),
      201,
      "issuing its token",
    ).json.data
    written.token = { organization, application: made.uuid, token: issued.token }
    written.rows.tokens = "an integration application's token"
  }

  // An agent's authorization, if the stack lets agents connect.
  const registered = await browser().send("POST", "/oauth/register", { client_name: `Carry-over (${build})`, redirect_uris: ["http://127.0.0.1:50000/callback"] })
  if (registered.status === 200 || registered.status === 201) {
    const client = registered.json.client_id
    const verifier = randomBytes(32).toString("base64url")
    const challenge = base64url(createHash("sha256").update(verifier).digest())
    const query = new URLSearchParams({
      response_type: "code",
      client_id: client,
      redirect_uri: "http://127.0.0.1:50000/callback",
      code_challenge: challenge,
      code_challenge_method: "S256",
      state: "carry-over",
      scope: "mcp:use",
    })
    await person.send("GET", `/oauth/authorize?${query}`, undefined, { Accept: "text/html" })
    const waiting = expect(await person.send("GET", "/api/v1/agent-authorizations/current"), 200, "the waiting authorization").json.data
    const answer = await person.send("POST", "/api/v1/agent-authorizations/approve", { auth_token: waiting.auth_token, organization_uuid: organization, access_level: "read" })
    // The organization does not let agents connect: the row is reported as not checked.
    if (answer.status === 403) return written
    const approved = expect(answer, 200, "approving the agent").json
    const code = new URL(approved.data.redirect_to).searchParams.get("code")
    const tokens = expect(
      await browser().send(
        "POST",
        "/oauth/token",
        new URLSearchParams({ grant_type: "authorization_code", client_id: client, redirect_uri: "http://127.0.0.1:50000/callback", code, code_verifier: verifier }),
      ),
      200,
      "redeeming the code",
    ).json
    written.oauth = { client, access: tokens.access_token, refresh: tokens.refresh_token }
    written.rows.oauth = "an agent's access and refresh tokens"
  }

  return written
}

async function organizationUuid(person) {
  const me = expect(await person.send("GET", "/api/v1/me"), 200, "/api/v1/me").json.data
  const found = (me.organizations ?? []).find((o) => o.slug === options.organization) ?? (me.organizations ?? [])[0]
  if (!found) throw new Error(`${options.organization}: the manager has no organization`)
  return found.uuid
}

// The checks: what the other build wrote, read here.

async function check(written) {
  const results = []
  const run = async (row, what, fn) => {
    try {
      await fn()
      results.push({ row, ok: true, what })
    } catch (error) {
      results.push({ row, ok: false, what, error: error.message })
    }
  }

  await run(ROWS.sessions, "the other build's session signs no one in (not carried over, by decision)", async () => {
    const old = browser(new Map(Object.entries(written.cookies)))
    const res = await old.send("GET", "/api/v1/me")
    if (res.status !== 401) throw new Error(`the old session answered ${res.status}`)
  })
  let person
  await run(ROWS.password, written.rows.password, async () => {
    person = browser()
    await person.send("GET", "/sanctum/csrf-cookie")
    expect(await person.send("POST", "/api/v1/auth/login", { email: options.person, password: written.password }), 202, "the password")
  })
  await run(ROWS.twoStep, `${written.rows.twoStep}: a code`, async () => {
    if (!person) throw new Error("the password did not sign in")
    expect(await person.send("POST", "/api/v1/auth/two-step", { code: totp(written.twoStep.secret) }), 200, "the authenticator's code")
    expect(await person.send("GET", "/api/v1/me"), 200, "signed in")
  })
  await run(ROWS.twoStep, `${written.rows.twoStep}: a recovery code`, async () => {
    const other = browser()
    await other.send("GET", "/sanctum/csrf-cookie")
    expect(await other.send("POST", "/api/v1/auth/login", { email: options.person, password: written.password }), 202, "the password")
    expect(await other.send("POST", "/api/v1/auth/two-step", { recovery_code: written.twoStep.codes[0] }), 200, "a recovery code")
  })
  await run(ROWS.roles, written.rows.roles, async () => {
    const now = await access(person)
    if (now !== written.access) throw new Error(`this build answers ${now}, the other answered ${written.access}`)
  })
  if (written.passkey) {
    await run(ROWS.passkeys, written.rows.passkeys, async () => {
      const guest = browser()
      await guest.send("GET", "/sanctum/csrf-cookie")
      const asked = expect(await guest.send("GET", "/api/v1/auth/passkeys/options"), 200, "sign-in options").json
      const credential = passkey(["sign", JSON.stringify(asked.options), written.passkey.handle, "1"], { PASSKEY_CREDENTIAL_ID: written.passkey.id })
      expect(await guest.send("POST", "/api/v1/auth/passkeys", { credential }), 200, "signing in with the passkey")
    })
  }
  if (written.token) {
    await run(ROWS.tokens, written.rows.tokens, async () => {
      expect(
        await browser().send("GET", `/api/integration/v1/organizations/${written.token.organization}/devices`, undefined, { Authorization: `Bearer ${written.token.token}` }),
        200,
        "reading devices with the token",
      )
    })
  }
  if (written.oauth) {
    await run(ROWS.oauth, `${written.rows.oauth}: the access token`, async () => {
      const res = await browser().send(
        "POST",
        "/mcp",
        { jsonrpc: "2.0", id: 1, method: "initialize", params: { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "carry-over", version: "1" } } },
        { Authorization: `Bearer ${written.oauth.access}`, Accept: "application/json, text/event-stream" },
      )
      if (res.status !== 200) throw new Error(`/mcp answered ${res.status} ${res.text.slice(0, 200)}`)
    })
    await run(ROWS.oauth, `${written.rows.oauth}: the refresh token`, async () => {
      expect(
        await browser().send("POST", "/oauth/token", new URLSearchParams({ grant_type: "refresh_token", client_id: written.oauth.client, refresh_token: written.oauth.refresh })),
        200,
        "refreshing",
      )
    })
  }
  await run(ROWS.activity, "the other build's log entries for the person", async () => {
    const saved = existsSync(options["admin-state"]) ? JSON.parse(readFileSync(options["admin-state"], "utf8")) : { codes: [] }
    const code = saved.codes.shift()
    const admin = await signIn(options.admin, process.env.API_CARRY_OVER_ADMIN_PASSWORD ?? seeded, code && { recovery_code: code })
    if (code) writeFileSync(options["admin-state"], JSON.stringify(saved), { mode: 0o600 })
    const res = expect(await admin.send("GET", "/api/v1/admin/activity"), 200, "the platform's activity")
    const entries = res.json.data ?? []
    const theirs = entries.filter((e) => JSON.stringify(e).includes(options.person) && Date.parse(e.created_at ?? e.at ?? 0) >= Date.parse(written.at) - 1000)
    if (theirs.length === 0) throw new Error(`none of the ${entries.length} latest entries is the person's since ${written.at}`)
  })
  return results
}

// Undoes what the runs left: the person's password and two-step sign-in, the passkeys,
// the applications and the agent connection.
async function tidy(written) {
  const person = await signIn(options.person, written.password, { recovery_code: written.twoStep.codes[1] })
  await confirmPassword(person, written.password)
  await person.send("DELETE", "/api/v1/me/two-step")
  const security = await person.send("GET", "/api/v1/me/security")
  for (const key of security.json?.data?.passkeys?.items ?? []) {
    if (String(key.name ?? "").startsWith("Carried over")) await person.send("DELETE", `/api/v1/me/passkeys/${key.id}`)
  }
  const connections = await person.send("GET", "/api/v1/me/agent-connections")
  for (const connection of connections.json?.data ?? []) {
    if (String(JSON.stringify(connection)).includes("Carry-over")) await person.send("DELETE", `/api/v1/me/agent-connections/${connection.uuid ?? connection.id}`)
  }
  const manager = await signIn(options.manager, seeded)
  const organization = await organizationUuid(manager)
  const apps = `/api/v1/organizations/${organization}/applications`
  for (const app of (await manager.send("GET", apps)).json?.data ?? []) {
    if (String(app.name).startsWith("Carried over") && !app.revoked_at) await manager.send("POST", `${apps}/${app.uuid}/revoke`, { revision: app.revision })
  }
  try {
    await resetPassword(options.person, seeded)
  } catch (error) {
    // A seeded password may be shorter than the reset page accepts.
    console.log(`${options.person} keeps this run's password, set their own in the database: ${error.message}`)
  }
}

const health = await fetch(`${options.api}/health/build`).then((r) => r.json())
const build = health.implementation
if (!build || health.owner !== build) {
  console.error(`the API at ${options.api} is the ${build} build, and the database is claimed by ${health.owner}: claim it first`)
  process.exit(2)
}
const state = existsSync(options.state) ? JSON.parse(readFileSync(options.state, "utf8")) : {}
if (state.written?.build === build) {
  console.error(`the ${build} build wrote the last values: claim the database for the other build, then run this again`)
  process.exit(2)
}

let results = []
if (state.written) {
  results = await check(state.written)
}
// What comes after the report: tidying up, or this build's own writes for the other one.
async function settle() {
  if (options.finish) {
    if (state.written) await tidy(state.written)
    rmSync(options.state, { force: true })
  } else {
    // The check used the authenticator's code of this half-minute and the first recovery
    // code; a used code does not sign in twice.
    const secondStep = state.written ? { recovery_code: state.written.twoStep.codes[1] } : undefined
    const written = await write(build, { secondStep })
    mkdirSync(dirname(options.state), { recursive: true })
    writeFileSync(options.state, JSON.stringify({ written }, null, 2), { mode: 0o600 })
  }
}

// The report: every row, checked or named.
const notChecked = {
  [ROWS.encrypted]:
    "no stack operation reads a stored secret back without changing what the stack runs on; CI opens every encrypted column both ways (Test_carry_over), and the rehearsal uses the adapters, gateways and webhooks the copy holds",
  [ROWS.billing]: "development stacks have no Stripe account; CI reads the billing tables both ways (Test_carry_over)",
}
if (!state.written) {
  await settle()
  console.log(`${build} wrote the carried-over values (${options.state}). Claim the database for the other build and run this again.`)
  process.exit(0)
}
let failed = 0
console.log(`Carried over from the ${state.written.build} build to the ${build} build:`)
for (const row of Object.values(ROWS)) {
  const mine = results.filter((r) => r.row === row)
  if (mine.length === 0) {
    const why = notChecked[row] ?? "the other build wrote none (no PHP for the passkey, no devices for an application, or agents are off)"
    console.log(`  NOT CHECKED  ${row}: ${why}`)
    continue
  }
  for (const r of mine) {
    if (!r.ok) failed++
    console.log(`  ${r.ok ? "ok          " : "FAILED      "} ${row}: ${r.what}${r.ok ? "" : ` — ${r.error}`}`)
  }
}
await settle()
process.exit(failed ? 1 : 0)
