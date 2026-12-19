#!/usr/bin/env node
// Moves a profile's devices to its latest version on a running stack, the way the
// portal will (spec 042, T035): preview, start, then follow the run to its end.
//
//   SEED_PASSWORD=... node tooling/verify-profile-migration.mjs \
//     --organization <uuid> --profile <uuid> [--email shared.operator@example.test] \
//     [--target <revision>] [--base http://127.0.0.1:8001] [--origin http://localhost:5173] [--preview-only]
//
// It prints the preview's counts and each device's outcome, never a token or password.
import { randomUUID } from "node:crypto"
import { setTimeout as delay } from "node:timers/promises"

function arg(name, fallback) {
  const at = process.argv.indexOf(`--${name}`)
  return at > 0 ? process.argv[at + 1] : fallback
}
const base = arg("base", "http://127.0.0.1:8001")
const origin = arg("origin", "http://localhost:5173")
const organization = arg("organization")
const profile = arg("profile")
if (!organization || !profile) {
  console.error("Name the --organization and the --profile.")
  process.exit(2)
}

const cookies = new Map()
async function call(method, path, body) {
  const headers = { Accept: "application/json", Origin: origin, Referer: `${origin}/` }
  const xsrf = cookies.get("XSRF-TOKEN")
  if (xsrf) headers["X-XSRF-TOKEN"] = decodeURIComponent(xsrf)
  if (body !== undefined) headers["Content-Type"] = "application/json"
  headers.Cookie = [...cookies].map(([name, value]) => `${name}=${value}`).join("; ")
  const response = await fetch(base + path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) })
  for (const line of response.headers.getSetCookie()) {
    const [pair] = line.split(";")
    const at = pair.indexOf("=")
    cookies.set(pair.slice(0, at), pair.slice(at + 1))
  }
  const text = await response.text()
  let json = {}
  try {
    json = JSON.parse(text)
  } catch {}
  return { status: response.status, json }
}
function must(result, ...statuses) {
  if (!statuses.includes(result.status)) {
    throw new Error(`answered ${result.status}: ${result.json?.message ?? ""}`)
  }
  return result.json
}

await call("GET", "/sanctum/csrf-cookie")
must(await call("POST", "/api/v1/auth/login", { email: arg("email", "shared.operator@example.test"), password: process.env.SEED_PASSWORD ?? "password" }), 200)

const path = `/api/v1/organizations/${organization}/device-profiles/${profile}/migrations`
const shown = must(await call("GET", `/api/v1/organizations/${organization}/device-profiles/${profile}`), 200).data
const target = Number(arg("target", shown.revision))
const preview = must(await call("POST", `${path}/preview`, { target_revision: target }), 200).data
console.log(`${shown.name}: to version ${target}; ready ${preview.ready}, this run ${preview.this_run}, skipped ${preview.skipped?.length ?? 0}`)
for (const version of preview.versions ?? []) {
  console.log(`  from version ${version.revision}: ${version.devices} devices, ${version.changes?.length ?? 0} parameter changes`)
}
for (const skip of preview.skipped ?? []) console.log(`  skipped ${skip.devices}: ${skip.message}`)
if (process.argv.includes("--preview-only") || !preview.can_confirm) process.exit(0)

const operation = randomUUID()
const started = must(await call("POST", path, { operation_uuid: operation, target_revision: target, preview_hash: preview.preview_hash }), 202).data
console.log(`run ${started.uuid}: ${started.status}`)
const again = await call("POST", path, { operation_uuid: operation, target_revision: target, preview_hash: preview.preview_hash })
console.log(`the same request again answers ${again.status} for run ${again.json?.data?.uuid}`)

const deadline = Date.now() + 5 * 60 * 1000
let run = started
while (["queued", "running"].includes(run.status) && Date.now() < deadline) {
  await delay(3000)
  run = must(await call("GET", `${path}/${started.uuid}`), 200).data
  console.log(`  ${run.status}: ${JSON.stringify(run.counts)}`)
}
for (const item of run.items ?? []) {
  console.log(`  ${item.device_name}: ${item.status} from version ${item.from_revision}${item.reason ? `, ${item.reason}` : ""}`)
}
process.exit(["succeeded", "partial_failure", "failed"].includes(run.status) ? 0 : 1)
