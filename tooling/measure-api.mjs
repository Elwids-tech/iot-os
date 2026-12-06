#!/usr/bin/env node
// The first slice's measurement (spec 041, T040, FR-022, SC-005; research R16): the
// four reads of the first slice, under load, against the PHP release image (php-fpm and
// nginx), a bench-only Octane image (deploy/docker/api/Dockerfile.octane-bench) and the
// Go image, each started beside a running dev stack with the same CPU cap, on the
// stack's database and runtime.
//
//   node tooling/measure-api.mjs --targets php,octane   # while the stack runs PHP
//   node tooling/measure-api.mjs --targets go --write   # after switching it to Go
//
// Options: --seconds 20 (per read), --clients 16, --cpus 4, --project iot-os-dev,
// --email acme.member@example.test (a seeded person; the password is
// API_MEASURE_PASSWORD or the seeded one), --write.
//
// One database has one owner, so a run measures only the targets of the build that
// owns it: PHP and Octane on a PHP stack, Go on a Go stack. Each target's environment
// is the stack api container's, less what that container's image sets, and PHP runs
// with APP_ENV=production and APP_DEBUG=false as a release does. The load comes from a
// container on the same Docker network, not through the host's port forwarding.
//
// Every run adds its rows to .local/measurements/api.jsonl. --write rewrites today's
// table in specs/041-laravel-go-api/measurements.md from the latest rows of each target
// and read, with the SC-005 verdict when all three targets have been measured. Notes
// written under the table after a line "<!-- notes -->" are kept.

import { execFile, execFileSync, spawn } from "node:child_process"
import { appendFileSync, existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs"
import { dirname, join, resolve } from "node:path"
import { fileURLToPath } from "node:url"

const self = fileURLToPath(import.meta.url)
const root = resolve(dirname(self), "..")

if (process.argv[2] === "--load") {
  await load(JSON.parse(process.argv[3]))
  process.exit(0)
}

const options = {
  targets: "",
  seconds: 20,
  clients: 16,
  cpus: 4,
  project: "iot-os-dev",
  email: "acme.member@example.test",
  write: false,
}
for (let i = 2; i < process.argv.length; i++) {
  const name = process.argv[i].replace(/^--/, "")
  if (name === "write") {
    options.write = true
    continue
  }
  if (!(name in options) || process.argv[i + 1] === undefined) {
    console.error(`unknown or incomplete option ${process.argv[i]}`)
    process.exit(2)
  }
  const value = process.argv[++i]
  options[name] = typeof options[name] === "number" ? Number(value) : value
}
const targets = options.targets.split(",").filter(Boolean)
const known = ["php", "octane", "go"]
if (!targets.length && !options.write) {
  console.error("name --targets php,octane or --targets go, or --write")
  process.exit(2)
}
for (const target of targets) {
  if (!known.includes(target)) throw new Error(`unknown target ${target}`)
}
const password = process.env.API_MEASURE_PASSWORD ?? "password"
const results = join(root, ".local/measurements/api.jsonl")
const docker = (...args) => execFileSync("docker", args, { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] }).trim()
const quietly = (...args) => {
  try {
    return docker(...args)
  } catch {
    return ""
  }
}

if (targets.length) {
  const stackApi = `${options.project}-api-1`
  const owner = docker("exec", `${options.project}-timescaledb-1`, "sh", "-c",
    'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc "select implementation from public.api_build where id = 1"')
  for (const target of targets) {
    const build = target === "go" ? "go" : "php"
    if (owner !== build) throw new Error(`the stack's database belongs to ${owner || "nobody"}: ${target} needs a ${build} stack`)
  }
  const internal = `${options.project}_internal`
  const bench = "iot-os-bench"
  if (!quietly("network", "inspect", bench)) docker("network", "create", bench)

  // The stack api container's environment, less its image's own variables.
  const imageEnv = new Set(JSON.parse(docker("image", "inspect", docker("inspect", stackApi, "--format", "{{.Image}}"), "--format", "{{json .Config.Env}}"))
    .map((line) => line.split("=")[0]))
  const stackEnv = JSON.parse(docker("inspect", stackApi, "--format", "{{json .Config.Env}}"))
    .filter((line) => !imageEnv.has(line.split("=")[0]))
  // Passed by name: docker reads each value from its own environment, so nothing is
  // written to disk and values may span lines.
  const withEnv = (extra) => {
    const values = {}
    for (const line of [...stackEnv, ...extra]) {
      const at = line.indexOf("=")
      values[line.slice(0, at)] = line.slice(at + 1)
    }
    return { flags: Object.keys(values).flatMap((key) => ["-e", key]), env: { ...process.env, ...values } }
  }
  // Created, joined to the stack's internal network, then started: an application that
  // reaches for the database as it starts finds it.
  const runWith = (extra, name, ...args) => {
    const { flags, env } = withEnv(extra)
    execFileSync("docker", ["create", ...flags, "--name", name, ...args], { encoding: "utf8", env, stdio: ["ignore", "pipe", "pipe"] })
    docker("network", "connect", internal, name)
    docker("start", name)
  }
  const dashboard = pickDashboard()

  {
    for (const target of targets) {
      console.log(`\n== ${target}`)
      const started = start(target)
      try {
        waitUntilUp(started.containers[0])
        const idle = await memory(started.containers)
        const rows = []
        for (const read of ["me", "devices", "latest", "dashboard"]) {
          const sampler = sample(started.containers)
          const measured = await runLoad({ read, dashboard })
          const peak = await sampler.stop()
          const row = { date: new Date().toISOString().slice(0, 10), at: new Date().toISOString(), target, read, ...measured,
            idle_mib: idle, peak_mib: peak, cpus: options.cpus, clients: options.clients, seconds: options.seconds, image: started.image }
          rows.push(row)
          console.log(`${read.padEnd(10)} ${String(row.rps).padStart(7)} req/s  p50 ${row.p50_ms} ms  p99 ${row.p99_ms} ms  failed ${row.failed}  peak ${peak} MiB`)
        }
        mkdirSync(dirname(results), { recursive: true })
        appendFileSync(results, rows.map((row) => JSON.stringify(row)).join("\n") + "\n")
      } finally {
        for (const container of started.containers) quietly("rm", "-f", container)
      }
    }
  }

  function pickDashboard() {
    // A dashboard the person can open in their first organization: the one with the
    // most panels that is open to the organization and not archived.
    const found = docker("exec", `${options.project}-timescaledb-1`, "sh", "-c",
      `psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc "select d.uuid from dashboards d join organization_user ou on ou.organization_id = d.organization_id join users u on u.id = ou.user_id where u.email = '${options.email.replace(/'/g, "")}' and d.access = 'organization' and d.archived_at is null order by jsonb_array_length(d.widgets) desc, d.id limit 1"`)
    if (!found) throw new Error(`${options.email} can open no dashboard to measure`)
    return found
  }

  // Starts a target on the bench network as `target`, joined to the stack's internal
  // network for the database and the runtime. Returns its containers, the serving one first.
  function start(target) {
    const common = ["--network", bench, "--cpus", String(options.cpus)]
    const release = ["APP_ENV=production", "APP_DEBUG=false"]
    if (target === "php") {
      for (const stage of ["api", "api-web"]) {
        docker("build", "--quiet", "-f", "deploy/docker/api/Dockerfile.release", "--target", stage, "-t", `iot-os-bench-php-${stage}`, root)
      }
      const fpm = "iot-os-bench-php"
      const web = "iot-os-bench-php-web"
      quietly("rm", "-f", fpm, web)
      runWith(release, fpm, ...common, "--network-alias", "api", "iot-os-bench-php-api")
      // nginx only passes requests on: one CPU beside php-fpm's cap.
      docker("run", "--detach", "--network", bench, "--cpus", "1", "--name", web, "--network-alias", "target", "iot-os-bench-php-api-web")
      return { containers: [web, fpm], image: "Dockerfile.release (php-fpm + nginx)" }
    }
    if (target === "octane") {
      docker("build", "--quiet", "-f", "deploy/docker/api/Dockerfile.octane-bench", "-t", "iot-os-bench-octane", root)
      const name = "iot-os-bench-octane"
      quietly("rm", "-f", name)
      runWith(release, name, ...common, "--network-alias", "target", "iot-os-bench-octane")
      return { containers: [name], image: "Dockerfile.octane-bench (FrankenPHP, 8 workers)" }
    }
    docker("build", "--quiet", "-f", "deploy/docker/api-go/Dockerfile", "-t", "iot-os-bench-go", root)
    const name = "iot-os-bench-go"
    quietly("rm", "-f", name)
    runWith([], name, ...common, "--network-alias", "target", "iot-os-bench-go")
    return { containers: [name], image: "deploy/docker/api-go/Dockerfile" }
  }

  function waitUntilUp(container) {
    for (let i = 0; i < 90; i++) {
      for (const url of ["http://target/up", "http://target:8000/up"]) {
        const status = quietly("run", "--rm", "--network", bench, "curlimages/curl:8.11.1", "-s", "-o", "/dev/null", "-w", "%{http_code}", "--max-time", "2", url)
        if (status === "200") return
      }
      execFileSync("sleep", ["1"])
    }
    throw new Error(`${container} did not come up: ${quietly("logs", "--tail", "20", container)}`)
  }

  function runLoad(job) {
    return new Promise((done, failed) => {
      const child = spawn("docker", ["run", "--rm", "--network", bench, "--cpus", "4", "-v", `${root}/tooling:/tooling:ro`, "node:22-alpine",
        "node", "/tooling/measure-api.mjs", "--load", JSON.stringify({ ...job, email: options.email, password, seconds: options.seconds, clients: options.clients })])
      let out = ""
      let err = ""
      child.stdout.on("data", (chunk) => (out += chunk))
      child.stderr.on("data", (chunk) => (err += chunk))
      child.on("close", (code) => (code === 0 ? done(JSON.parse(out.trim().split("\n").pop())) : failed(new Error(`the load failed: ${err.slice(-800)}`))))
    })
  }
}

if (options.write) writeTable()

// Memory in MiB of the given containers together, now.
async function memory(containers) {
  let total = 0
  for (const container of containers) {
    const usage = await new Promise((done) =>
      execFile("docker", ["stats", "--no-stream", "--format", "{{.MemUsage}}", container], { encoding: "utf8" }, (error, out) => done(error ? "" : out)))
    const match = usage.split("/")[0].trim().match(/^([\d.]+)\s*([KMG]i?B)$/)
    if (!match) continue
    const value = Number(match[1])
    total += match[2].startsWith("G") ? value * 1024 : match[2].startsWith("K") ? value / 1024 : value
  }
  return Math.round(total)
}

// The highest memory while a read runs, sampled as often as `docker stats` answers.
function sample(containers) {
  let peak = 0
  let running = true
  const loop = (async () => {
    while (running) {
      peak = Math.max(peak, await memory(containers))
    }
  })()
  return { stop: async () => ((running = false), await loop, peak) }
}

// Inside the load container: sign in, then keep `clients` requests open for `seconds`.
async function load(job) {
  const base = await (async () => {
    for (const candidate of ["http://target:8000", "http://target"]) {
      try {
        if ((await fetch(`${candidate}/up`)).status === 200) return candidate
      } catch {}
    }
    throw new Error("no target answers")
  })()
  const jar = new Map()
  const send = async (method, path, body) => {
    const headers = { Accept: "application/json", Origin: "http://localhost:5173", Referer: "http://localhost:5173/" }
    if (jar.get("XSRF-TOKEN")) headers["X-XSRF-TOKEN"] = decodeURIComponent(jar.get("XSRF-TOKEN"))
    if (body) headers["Content-Type"] = "application/json"
    if (jar.size) headers.Cookie = [...jar].map(([k, v]) => `${k}=${v}`).join("; ")
    const response = await fetch(base + path, { method, headers, body: body && JSON.stringify(body) })
    for (const cookie of response.headers.getSetCookie()) {
      const [pair] = cookie.split(";")
      const at = pair.indexOf("=")
      jar.set(pair.slice(0, at), pair.slice(at + 1))
    }
    return response
  }
  await send("GET", "/sanctum/csrf-cookie").then((response) => response.arrayBuffer())
  const login = await send("POST", "/api/v1/auth/login", { email: job.email, password: job.password })
  if (login.status !== 200) throw new Error(`sign-in answered ${login.status}: ${await login.text()}`)
  const me = await (await send("GET", "/api/v1/me")).json()
  const organization = me.data.organizations[0].uuid
  const listed = await send("GET", `/api/v1/organizations/${organization}/devices?sort=-last_seen&per_page=1`)
  const list = await listed.json()
  if (listed.status !== 200 || !list.data?.length) throw new Error(`the device list answered ${listed.status}: ${JSON.stringify(list).slice(0, 300)}`)
  const device = list.data[0].uuid
  const path = {
    me: "/api/v1/me",
    devices: `/api/v1/organizations/${organization}/devices`,
    latest: `/api/v1/organizations/${organization}/devices/${device}/measurements/latest`,
    dashboard: `/api/v1/organizations/${organization}/dashboards/${job.dashboard}`,
  }[job.read]

  const run = async (seconds, keep) => {
    const end = performance.now() + seconds * 1000
    const times = []
    let failed = 0
    await Promise.all(Array.from({ length: job.clients }, async () => {
      while (performance.now() < end) {
        const begun = performance.now()
        try {
          const response = await send("GET", path)
          await response.arrayBuffer()
          if (response.status !== 200) failed++
        } catch {
          failed++
        }
        if (keep) times.push(performance.now() - begun)
      }
    }))
    return { times, failed }
  }
  await run(3, false)
  const { times, failed } = await run(job.seconds, true)
  times.sort((a, b) => a - b)
  const at = (q) => Math.round(times[Math.min(times.length - 1, Math.floor(q * times.length))] * 10) / 10
  console.log(JSON.stringify({ path, requests: times.length, failed, rps: Math.round(times.length / job.seconds), p50_ms: at(0.5), p99_ms: at(0.99) }))
}

// Today's table from the latest row of each target and read, with the verdict.
function writeTable() {
  const file = join(root, "specs/041-laravel-go-api/measurements.md")
  const rows = existsSync(results) ? readFileSync(results, "utf8").trim().split("\n").filter(Boolean).map((line) => JSON.parse(line)) : []
  const today = new Date().toISOString().slice(0, 10)
  const latest = new Map()
  for (const row of rows.filter((row) => row.date === today)) latest.set(`${row.target}/${row.read}`, row)
  if (!latest.size) throw new Error(`no measurement from ${today} in ${results}`)
  const reads = ["me", "devices", "latest", "dashboard"]
  const names = { me: "`/api/v1/me`", devices: "Device list (first page)", latest: "Device latest measurement", dashboard: "Dashboard show" }
  const first = [...latest.values()][0]
  const lines = [
    `## ${today}`,
    "",
    `${first.clients} clients for ${first.seconds} s per read after 3 s of warm-up, each target capped at ${first.cpus} CPUs`,
    "(nginx beside php-fpm gets one more), on the local dev stack's database and runtime,",
    "signed in as a seeded member; the load runs in a container on the same network.",
    "Memory is the target's containers together: at rest before the first read, and the",
    "highest while each read ran.",
    "",
    "| Read | Target | req/s | p50 ms | p99 ms | Failed | Memory at rest MiB | Peak MiB |",
    "| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |",
  ]
  for (const read of reads) {
    for (const target of known) {
      const row = latest.get(`${target}/${read}`)
      if (row) lines.push(`| ${names[read]} | ${target} | ${row.rps} | ${row.p50_ms} | ${row.p99_ms} | ${row.failed} | ${row.idle_mib} | ${row.peak_mib} |`)
    }
  }
  lines.push("")
  const complete = reads.every((read) => known.every((target) => latest.has(`${target}/${read}`)))
  if (complete) {
    const faster = reads.every((read) => latest.get(`go/${read}`).rps >= 2 * latest.get(`octane/${read}`).rps)
    const lighter = reads.every((read) => latest.get(`go/${read}`).rps >= latest.get(`octane/${read}`).rps &&
      latest.get(`go/${read}`).peak_mib * 2 <= latest.get(`octane/${read}`).peak_mib)
    const clean = reads.every((read) => latest.get(`go/${read}`).failed === 0)
    const ratios = reads.map((read) => `${names[read]} ${(latest.get(`go/${read}`).rps / latest.get(`octane/${read}`).rps).toFixed(1)}×`).join(", ")
    lines.push(`Go against Octane, requests per second: ${ratios}.`)
    lines.push("")
    lines.push(`**SC-005 ${clean && (faster || lighter) ? "is met" : "is not met"}**: ${
      !clean ? "the Go build failed requests" : faster ? "the Go build serves at least twice Octane's requests per second on every read, with no failed requests"
        : lighter ? "the Go build serves at least Octane's load in less than half its memory on every read, with no failed requests"
        : "the Go build serves neither twice Octane's requests per second nor the same load in half the memory on every read"}.`)
  } else {
    lines.push("Not every target has been measured today, so there is no verdict yet.")
  }
  lines.push("")

  const header = "# Measurements: the first slice (spec 041)\n\nWritten by `tooling/measure-api.mjs --write` (T040). Each dated section replaces the one\nof the same day; older ones stay.\n\n"
  let existing = existsSync(file) ? readFileSync(file, "utf8") : header
  // The generated part of a day's section ends at its verdict; notes written by hand
  // after the line "<!-- notes -->" stay.
  const section = new RegExp(`## ${today}\\n[\\s\\S]*?(?=\\n<!-- notes -->|\\n## |$)`)
  existing = section.test(existing) ? existing.replace(section, lines.join("\n").trimEnd() + "\n") : existing.trimEnd() + "\n\n" + lines.join("\n")
  writeFileSync(file, existing.trimEnd() + "\n")
  console.log(`wrote ${file}`)
}
