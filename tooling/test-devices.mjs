#!/usr/bin/env node
import { spawn, spawnSync } from "node:child_process"
import { mkdtempSync, readFileSync, writeFileSync, openSync } from "node:fs"
import { tmpdir } from "node:os"
import { dirname, resolve, join } from "node:path"
import { fileURLToPath } from "node:url"
import { createServer } from "node:net"
import { randomBytes } from "node:crypto"
import { startDeliverySinks, vapidKeys } from "./lib/delivery-sinks.mjs"

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..")
const directory = mkdtempSync(join(tmpdir(), "iot-devices-v1-"))
const project = "iot-devices-test-" + randomBytes(3).toString("hex")
const ports = {
  postgres: 55435,
  mqtt: 18885,
  brokerAdmin: 18086,
  nats: 14225,
  api: 8016,
  runtime: 8086,
  portal: 4176,
  admin: 4177,
  // Where alert mail and browser pushes land (tooling/lib/delivery-sinks.mjs).
  mail: 12525,
  push: 18087,
}
const children = []
const names = new Set()
let baseEnv = { ...process.env }
let dockerStarted = false
let cleaning = false
let stopSinks = () => {}
const compose = [
  "compose",
  "--project-name",
  project,
  "--env-file",
  join(directory, "devices.env"),
  "-f",
  join(root, "deploy/compose/compose.devices-test.yml"),
]

async function available(port) {
  await new Promise((resolve, reject) => {
    const server = createServer()
    server.once("error", reject)
    server.listen(port, "127.0.0.1", () => server.close(resolve))
  })
}
function run(command, args, options = {}) {
  return new Promise((resolve, reject) => {
    const child = spawn(command, args, {
      cwd: options.cwd ?? root,
      env: options.env ?? baseEnv,
      stdio: options.stdio ?? "pipe",
    })
    let output = ""
    child.stdout?.on("data", (bytes) => {
      output += bytes
    })
    child.stderr?.on("data", (bytes) => {
      output += bytes
    })
    child.on("error", reject)
    child.on("exit", (code) =>
      code === 0
        ? resolve(output)
        : reject(
            new Error(`${command} failed (${code}): ${output.slice(-6000)}`),
          ),
    )
  })
}
function background(name, command, args, options = {}) {
  const log = openSync(join(directory, `${name}.log`), "a", 0o600)
  const child = spawn(command, args, {
    cwd: options.cwd ?? root,
    env: options.env ?? baseEnv,
    stdio: ["ignore", log, log],
    detached: true,
  })
  writeFileSync(
    join(directory, `${name}-process.json`),
    JSON.stringify({
      pid: child.pid,
      command,
      args,
      cwd: options.cwd ?? root,
      env: options.env ?? baseEnv,
    }),
    { mode: 0o600 },
  )
  children.push(child)
  names.add(name)
  child.on("exit", (code) => {
    if (!cleaning)
      console.error(`${name} exited (${code}); see ${directory}/${name}.log`)
  })
  return child
}
async function waitFor(url, seconds = 60) {
  const deadline = Date.now() + seconds * 1000
  while (Date.now() < deadline) {
    try {
      if ((await fetch(url)).ok) return
    } catch {}
    await new Promise((resolve) => setTimeout(resolve, 500))
  }
  throw new Error(`Service did not become ready: ${url}`)
}
async function cleanup() {
  if (cleaning) return
  cleaning = true
  stopSinks()
  for (const child of children.reverse()) {
    try {
      process.kill(-child.pid, "SIGTERM")
    } catch {}
  }
  // The recovery check restarts services itself and writes their new ids here.
  for (const name of names) {
    try {
      process.kill(-JSON.parse(readFileSync(join(directory, `${name}-process.json`), "utf8")).pid, "SIGTERM")
    } catch {}
  }
  if (dockerStarted)
    await run("docker", [
      ...compose,
      "down",
      "--volumes",
      "--remove-orphans",
    ]).catch(console.error)
}
/** Builds the API, prepares its database as a stack does, and starts it with its workers. */
async function startApi(apiEnv, secrets) {
  console.log("Building the API; migrating and seeding the disposable database…")
  const cwd = join(root, "apps/api-go")
  const address = `127.0.0.1:${ports.postgres}/iot_devices_test?sslmode=disable`
  const owner = `postgres://devices_test:${secrets.DEVICE_TEST_DB_PASSWORD}@${address}`
  const password = randomBytes(18).toString("hex")
  const binary = join(directory, "api")
  await run(process.execPath, ["tooling/api-go/prebuild.mjs"])
  await run("go", ["build", "-o", binary, "."], { cwd, env: { ...baseEnv, GOWORK: "off" } })
  const env = { ...apiEnv, DATABASE_URL: `postgres://iot_api_go:${password}@${address}` }
  const command = (args, environment = env) => run(binary, args, { cwd, env: environment })
  await command(["platform:migrate"], { ...apiEnv, DATABASE_URL: owner })
  // The application's own role: rows in `public`, structure in `api_go` only.
  await run("sh", ["tooling/api-go/ensure-db-role"], {
    env: { ...baseEnv, DATABASE_URL: owner, API_GO_DB_PASSWORD: password },
  })
  await command(["migrate", "--force"])
  await command(["demo:seed"])
  await command([
    "devices:prepare-simulator",
    `--output=${directory}/simulator.json`,
    `--broker=ssl://localhost:${ports.mqtt}`,
    `--ca=${secrets.DEVICE_CERT_DIR}/ca.crt`,
  ])
  // The embedded SDK check puts its meters on this profile.
  await command(["devices:prepare-water-meter-profile"])
  background("api", binary, ["serve"], { cwd, env })
  await waitFor(`http://127.0.0.1:${ports.api}/up`)
  background("automation-worker", binary, ["automation:work"], { cwd, env })
  background("alerts-worker", binary, ["queue:work", "--queue=alerts", "--sleep=1", "--max-time=3600"], { cwd, env })
  background("default-worker", binary, ["queue:work", "--queue=default", "--sleep=1", "--max-time=3600"], { cwd, env })
}
process.on("SIGINT", () => cleanup().then(() => process.exit(0)))
process.on("SIGTERM", () => cleanup().then(() => process.exit(0)))

try {
  for (const port of Object.values(ports)) await available(port)
  console.log(`Isolated Devices environment: ${directory}`)
  await run(process.execPath, ["tooling/devices-setup.mjs", directory])
  const secrets = Object.fromEntries(
    readFileSync(join(directory, "devices.env"), "utf8")
      .trim()
      .split("\n")
      .map((line) => {
        const i = line.indexOf("=")
        return [line.slice(0, i), line.slice(i + 1)]
      }),
  )
  baseEnv = { ...baseEnv, ...secrets }
  console.log("Starting isolated TimescaleDB, Mosquitto TLS, and JetStream…")
  dockerStarted = true
  await run("docker", [
    ...compose,
    "up",
    "-d",
    "--wait",
    "--wait-timeout",
    "150",
  ])
  // broker-admin is the only client that changes broker credentials and ACLs.
  await run(
    "go",
    ["build", "-o", join(directory, "broker-admin"), "./cmd/broker-admin"],
    { cwd: join(root, "services/runtime") },
  )
  background("broker-admin", join(directory, "broker-admin"), [], {
    env: {
      ...baseEnv,
      BROKER_ADMIN_HTTP_ADDRESS: `127.0.0.1:${ports.brokerAdmin}`,
      BROKER_ADDRESS: `ssl://localhost:${ports.mqtt}`,
      BROKER_TLS_SERVER_NAME: "localhost",
      BROKER_CA_FILE: `${secrets.DEVICE_CERT_DIR}/ca.crt`,
      BROKER_ADMIN_USERNAME: "iot-admin",
      BROKER_ADMIN_PASSWORD: secrets.MOSQUITTO_ADMIN_PASSWORD,
    },
  })
  await waitFor(`http://127.0.0.1:${ports.brokerAdmin}/health/ready`)
  stopSinks = await startDeliverySinks(directory, ports)
  const vapid = vapidKeys()
  const apiEnv = {
    ...baseEnv,
    APP_ENV: "testing",
    APP_DEBUG: "false",
    APP_KEY: "base64:" + randomBytes(32).toString("base64"),
    APP_URL: `http://127.0.0.1:${ports.api}`,
    SESSION_DRIVER: "database",
    CACHE_STORE: "database",
    QUEUE_CONNECTION: "database",
    SERVER_HOST: "127.0.0.1",
    SERVER_PORT: String(ports.api),
    // Mail goes to the harness's own SMTP server, and push is on with a key pair made
    // for this run: verify-automation follows an alert to the mailbox and a browser.
    MAIL_MAILER: "smtp",
    MAIL_HOST: "127.0.0.1",
    MAIL_PORT: String(ports.mail),
    MAIL_FROM_ADDRESS: "alerts@example.test",
    WEBPUSH_VAPID_SUBJECT: "mailto:alerts@example.test",
    WEBPUSH_VAPID_PUBLIC_KEY: vapid.publicKey,
    WEBPUSH_VAPID_PRIVATE_KEY: vapid.privateKey,
    LOG_CHANNEL: "stderr",
    SANCTUM_STATEFUL_DOMAINS: `127.0.0.1:${ports.portal},127.0.0.1:${ports.admin},127.0.0.1:${ports.api}`,
    CORS_ALLOWED_ORIGINS: `http://127.0.0.1:${ports.portal},http://127.0.0.1:${ports.admin}`,
    DEVICE_RUNTIME_URL: `http://127.0.0.1:${ports.runtime}`,
    DEVICE_MQTT_URL: `ssl://localhost:${ports.mqtt}`,
    // Firmware kits carry the public broker address and CA; here both are this harness's.
    DEVICE_MQTT_PUBLIC_URL: `ssl://localhost:${ports.mqtt}`,
    DEVICE_MQTT_CA_FILE: `${secrets.DEVICE_CERT_DIR}/ca.crt`,
    DEVICE_BROKER_ADMIN_URL: `http://127.0.0.1:${ports.brokerAdmin}`,
    DEVICE_BROKER_ADMIN_TOKEN: secrets.DEVICE_BROKER_ADMIN_TOKEN,
  }
  const environment = { directory, project, ports, apiEnv, ...secrets }
  writeFileSync(
    join(directory, "environment.json"),
    JSON.stringify(environment, null, 2),
    { mode: 0o600 },
  )
  await startApi(apiEnv, secrets)
  console.log("Checking protocol, storage, retention, and recovery contracts…")
  const runtimeTest = await run("go", ["test", "-race", "-p", "1", "./..."], {
    cwd: join(root, "services/runtime"),
    env: {
      ...baseEnv,
      DEVICE_TEST_DATABASE_URL: `postgres://devices_test:${secrets.DEVICE_TEST_DB_PASSWORD}@127.0.0.1:${ports.postgres}/iot_devices_test?sslmode=disable`,
      DEVICE_TEST_NATS_URL: `nats://127.0.0.1:${ports.nats}`,
    },
  })
  writeFileSync(join(directory, "runtime-tests.log"), runtimeTest)
  console.log("Building and starting the device runtime…")
  await run(
    "go",
    ["build", "-o", join(directory, "runtime"), "./cmd/runtime"],
    { cwd: join(root, "services/runtime") },
  )
  background("runtime", join(directory, "runtime"), [], {
    env: {
      ...baseEnv,
      IOT_RUNTIME_HTTP_ADDRESS: `127.0.0.1:${ports.runtime}`,
      DEVICE_CONTROL_URL: `http://127.0.0.1:${ports.api}/api/internal/devices`,
      DEVICE_DATABASE_URL: `postgres://devices_test:${secrets.DEVICE_TEST_DB_PASSWORD}@127.0.0.1:${ports.postgres}/iot_devices_test?sslmode=disable`,
      DEVICE_MQTT_CA_FILE: `${secrets.DEVICE_CERT_DIR}/ca.crt`,
      NATS_URL: `nats://127.0.0.1:${ports.nats}`,
    },
  })
  await waitFor(`http://127.0.0.1:${ports.runtime}/health/ready`)
  const python =
    process.env.DEVICE_SIMULATOR_PYTHON ?? join(directory, "python/bin/python")
  if (!process.env.DEVICE_SIMULATOR_PYTHON) {
    await run("python3", ["-m", "venv", join(directory, "python")])
    await run(python, [
      "-m",
      "pip",
      "install",
      "-r",
      "tooling/simulators/requirements.txt",
    ])
  }
  console.log(
    (await run(python, ["tooling/verify-devices-contracts.py"])).trim(),
  )
  background("simulator", python, [
    "tooling/simulators/sparkplug_simulator.py",
    "--config",
    join(directory, "simulator.json"),
    "--state-file",
    join(directory, "simulator-state"),
  ])
  const frontendEnv = {
    ...baseEnv,
    VITE_API_URL: `http://127.0.0.1:${ports.api}`,
    VITE_PORTAL_URL: `http://127.0.0.1:${ports.portal}`,
    VITE_ADMIN_URL: `http://127.0.0.1:${ports.admin}`,
  }
  background(
    "portal",
    "pnpm",
    [
      "exec",
      "vite",
      "--host",
      "127.0.0.1",
      "--port",
      String(ports.portal),
      "--strictPort",
    ],
    { cwd: join(root, "apps/portal"), env: frontendEnv },
  )
  background(
    "admin",
    "pnpm",
    [
      "exec",
      "vite",
      "--host",
      "127.0.0.1",
      "--port",
      String(ports.admin),
      "--strictPort",
    ],
    { cwd: join(root, "apps/admin"), env: frontendEnv },
  )
  await waitFor(`http://127.0.0.1:${ports.portal}`)
  console.log(
    `Devices environment ready: portal http://127.0.0.1:${ports.portal}; admin http://127.0.0.1:${ports.admin}`,
  )
  console.log(`Private test configuration and logs: ${directory}`)
  writeFileSync(join(directory, "harness.pid"), String(process.pid))
  if (process.argv.includes("--serve")) await new Promise(() => {})
  else {
    await run(
      process.execPath,
      ["tooling/verify-devices.mjs", join(directory, "environment.json")],
      { stdio: "inherit" },
    )
    await run(process.execPath, ["tooling/verify-automation.mjs", join(directory, "environment.json")], { stdio: "inherit" })
    if (!process.argv.includes("--automation-only")) await run(
      process.execPath,
      [
        "tooling/verify-devices-browser.mjs",
        join(directory, "environment.json"),
      ],
      { stdio: "inherit" },
    )
    if (!process.argv.includes("--automation-only")) await run(
      process.execPath,
      [
        "tooling/verify-devices-recovery.mjs",
        join(directory, "environment.json"),
      ],
      { stdio: "inherit" },
    )
    // The embedded SDK check builds a gateway kit's simulator, so it needs a C toolchain.
    if (!process.argv.includes("--automation-only")) {
      const missing = ["cc", "cmake", "unzip"].filter(
        (tool) => spawnSync("sh", ["-c", `command -v ${tool}`]).status !== 0,
      )
      if (missing.length)
        console.log(`Skipping verify-embedded-sdk.mjs: ${missing.join(", ")} not on the PATH.`)
      else
        await run(
          process.execPath,
          ["tooling/verify-embedded-sdk.mjs", join(directory, "environment.json")],
          { stdio: "inherit" },
        )
    }
    await cleanup()
  }
} catch (error) {
  console.error(error.message)
  if (dockerStarted) {
    const logs = await run("docker", [
      ...compose,
      "logs",
      "--no-color",
      "--tail",
      "80",
    ]).catch(() => "Unable to collect service logs")
    writeFileSync(join(directory, "services.log"), logs, { mode: 0o600 })
    console.error(logs.slice(-5000))
  }
  console.error(`Evidence retained in ${directory}`)
  await cleanup()
  process.exitCode = 1
}
