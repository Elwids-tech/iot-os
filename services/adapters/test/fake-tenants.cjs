// What the adapter manager works with, for its tests: a `docker` and an `openssl` on the
// PATH, each tenant's broker with its Dynamic Security accounts, and each tenant's
// Node-RED. Only openssl is the real one, behind a wrapper that can be told to fail.
// Load this before manager.cjs: it sets the manager's environment and its MQTT client.
const { EventEmitter } = require("node:events");
const { execFileSync } = require("node:child_process");
const fs = require("node:fs");
const http = require("node:http");
const os = require("node:os");
const path = require("node:path");

const root = fs.mkdtempSync(path.join(os.tmpdir(), "manager-"));
const at = (...parts) => path.join(root, ...parts);
const state = at("state");
const bin = at("bin");
for (const directory of [state, bin, at("containers"), at("fail")]) fs.mkdirSync(directory);
const TOKEN = "manager-token-".padEnd(40, "x");
const ADMIN_PASSWORD = "tenant-admin-".padEnd(40, "x");
const realOpenssl = execFileSync("sh", ["-c", "command -v openssl"], { encoding: "utf8" }).trim();

// fail/<command> holds a pattern: the next call whose arguments match it fails, once.
fs.writeFileSync(path.join(bin, "docker"), `#!${process.execPath}
const fs = require("node:fs");
const root = ${JSON.stringify(root)};
const args = process.argv.slice(2);
const secrets = Object.fromEntries(["BOOTSTRAP_PASSWORD", "IOT_NODE_RED_ADMIN_TOKEN", "IOT_NODE_RED_CREDENTIAL_SECRET"].filter((n) => process.env[n]).map((n) => [n, process.env[n]]));
fs.appendFileSync(root + "/docker.log", JSON.stringify({ args, env: secrets }) + "\\n");
const file = (name) => root + "/containers/" + name + ".json";
try {
  if (new RegExp(fs.readFileSync(root + "/fail/docker", "utf8")).test(args.join(" "))) {
    fs.rmSync(root + "/fail/docker");
    process.exit(1);
  }
} catch {}
const last = args[args.length - 1];
if (args[0] === "inspect") {
  if (!fs.existsSync(file(last))) process.exit(1);
  process.stdout.write("[" + fs.readFileSync(file(last), "utf8") + "]");
} else if (args[0] === "image") process.stdout.write("id-of-" + last + "\\n");
else if (args[0] === "run" && args[1] === "-d") {
  const name = args[args.indexOf("--name") + 1];
  if (fs.existsSync(file(name))) process.exit(125);
  const labels = Object.fromEntries(args.flatMap((a, i) => (args[i - 1] === "--label" ? [[a.slice(0, a.indexOf("=")), a.slice(a.indexOf("=") + 1)]] : [])));
  fs.writeFileSync(file(name), JSON.stringify({ Image: "id-of-" + last, Config: { Labels: labels }, args, env: secrets, starts: 1, created: process.pid }));
} else if (args[0] === "start") {
  const container = JSON.parse(fs.readFileSync(file(last), "utf8"));
  fs.writeFileSync(file(last), JSON.stringify({ ...container, starts: container.starts + 1 }));
} else if (args[0] === "rm") fs.rmSync(file(last));
`, { mode: 0o755 });
// "after:<pattern>" fails once the real openssl has begun its output, as a full disk does.
fs.writeFileSync(path.join(bin, "openssl"), `#!/bin/sh
fail=${root}/fail/openssl
pattern=$(cat "$fail" 2>/dev/null)
if [ -n "$pattern" ] && echo "$*" | grep -Eq -- "\${pattern#after:}"; then
  rm "$fail"
  case "$pattern" in after:*)
    while [ $# -gt 0 ]; do [ "$1" = -out ] && head -c 40 /dev/zero | tr '\\0' x > "$2"; shift; done;;
  esac
  exit 1
fi
echo "$*" >> ${root}/openssl.log
exec ${realOpenssl} "$@"
`, { mode: 0o755 });

Object.assign(process.env, {
  PATH: bin + path.delimiter + process.env.PATH,
  IOT_ADAPTER_STATE_DIR: state,
  IOT_ADAPTER_HOST_STATE_DIR: "/host/adapters",
  IOT_ADAPTER_DOCKER_NETWORK: "platform-test",
  IOT_ADAPTER_MANAGER_TOKEN: TOKEN,
  IOT_ADAPTER_PROJECT: "manager-test",
  IOT_ADAPTER_PUBLIC_HOST: "mqtt.example.com",
  IOT_ADAPTER_CALLBACK_URL: "http://api.test/events",
  IOT_ADAPTER_RUNTIME_IMAGE: "example/runtime:test",
  IOT_ADAPTER_BROKER_IMAGE: "example/broker:test",
});

const lines = (file) => (fs.existsSync(at(file)) ? fs.readFileSync(at(file), "utf8").trim().split("\n") : []);
const container = (name) => (fs.existsSync(at("containers", name + ".json")) ? JSON.parse(fs.readFileSync(at("containers", name + ".json"), "utf8")) : null);
const failOnce = (command, pattern) => fs.writeFileSync(at("fail", command), pattern);

// The files the manager gives to the broker's and the runtime's own users. Only root may
// do that, and the tests need not run as root.
const owners = new Map();
let refuseChown = null;
require("node:fs/promises").chown = async (file, uid) => {
  if (refuseChown?.test(file)) {
    refuseChown = null;
    throw Object.assign(Error("EPERM"), { code: "EPERM" });
  }
  owners.set(path.relative(state, file), uid);
};

// A write that stops halfway, as a full disk or a killed process leaves it.
let tear = null;
const { writeFile } = require("node:fs/promises");
require("node:fs/promises").writeFile = async (file, data, options) => {
  if (!tear?.test(file)) return writeFile(file, data, options);
  tear = null;
  await writeFile(file, data.slice(0, data.length / 2), options);
  throw Object.assign(Error("ENOSPC"), { code: "ENOSPC" });
};

// The tenant brokers, by host name: what mosquitto_ctrl would show of each.
const brokers = new Map();
const broker = (host) => {
  if (!brokers.has(host)) brokers.set(host, { clients: {}, roles: {}, defaults: {}, commands: [], refuse: null });
  return brokers.get(host);
};
const COMMANDS = {
  setDefaultACLAccess: (b, c) => void (b.defaults = Object.fromEntries(c.acls.map((a) => [a.acltype, a.allow]))),
  createRole: (b, c) => (b.roles[c.rolename] ? "Role already exists" : void (b.roles[c.rolename] = [])),
  createClient: (b, c) => (b.clients[c.username] ? "Client already exists" : void (b.clients[c.username] = { enabled: true, roles: [] })),
  modifyRole: (b, c) => (b.roles[c.rolename] ? void (b.roles[c.rolename] = c.acls) : "Role not found"),
  modifyClient: (b, c) => (b.clients[c.username] ? void Object.assign(b.clients[c.username], { password: c.password, roles: c.roles.map((r) => r.rolename) }) : "Client not found"),
  enableClient: (b, c) => (b.clients[c.username] ? void (b.clients[c.username].enabled = true) : "Client not found"),
  disableClient: (b, c) => (b.clients[c.username] ? void (b.clients[c.username].enabled = false) : "Client not found"),
  deleteClient: (b, c) => (b.clients[c.username] ? void delete b.clients[c.username] : "Client not found"),
  deleteRole: (b, c) => (b.roles[c.rolename] ? void delete b.roles[c.rolename] : "Role not found"),
};
const connections = [];
let vendor = () => ({ granted: 1 });
function connect(url, options) {
  connections.push({ url, options });
  const host = new URL(url).hostname;
  const client = new EventEmitter();
  client.end = () => client.removeAllListeners("message");
  const tenant = /^(adapter-.+)-mqtt$/.test(host);
  if (!tenant) {
    const answer = vendor(url, options);
    client.subscribe = (topics, _, callback) => setImmediate(callback, null, topics.map((topic) => ({ topic, qos: answer.granted })));
    setImmediate(() => client.emit(answer.error ? "error" : "connect", Error("refused")));
    return client;
  }
  client.on("error", () => {});
  setImmediate(() => {
    const running = container(host);
    const ca = /-v \/host\/adapters\/([^/]+)\/tls/.exec(running?.args.join(" ") || "")?.[1];
    const trusted = ca && fs.readFileSync(path.join(state, ca, "tls", "ca.crt"), "utf8") === options.ca && options.rejectUnauthorized;
    client.emit(trusted && options.username === "adapter-admin" && options.password === ADMIN_PASSWORD ? "connect" : "error", Error("refused"));
  });
  client.subscribe = (topic, _, callback) => setImmediate(callback, null, [{ topic, qos: 1 }]);
  client.publish = (_, payload) => {
    const b = broker(host);
    // Long enough for another tenant's request to come in between.
    setTimeout(() => {
      const { commands } = JSON.parse(payload);
      if (b.refuse?.(commands)) return client.emit("message", "response", Buffer.from(JSON.stringify({ responses: [{ error: "Internal error" }] })));
      const responses = commands.map((command) => {
        b.commands.push(command);
        const error = COMMANDS[command.command](b, command);
        return { command: command.command, ...(error ? { error } : {}) };
      });
      client.emit("message", "response", Buffer.from(JSON.stringify({ responses })));
    }, 20);
  };
  return client;
}
const mqtt = require.resolve("mqtt");
require.cache[mqtt] = { id: mqtt, filename: mqtt, loaded: true, exports: { connect } };

// Each tenant's Node-RED: the flows of its admin API, and the platform's OPC UA route.
const runtimes = new Map();
const runtime = (host) => {
  if (!runtimes.has(host)) runtimes.set(host, { flows: [{ id: "someone-else", type: "tab" }], rev: 1, keep: null, opcua: null });
  return runtimes.get(host);
};
const realFetch = globalThis.fetch;
globalThis.fetch = async (url, options = {}) => {
  const { hostname, pathname } = new URL(url);
  if (!/^adapter-.+-runtime$/.test(hostname)) return realFetch(url, options);
  const token = container(hostname)?.env.IOT_NODE_RED_ADMIN_TOKEN;
  if (!token || options.headers.Authorization !== "Bearer " + token) return new Response("", { status: 401 });
  const node = runtime(hostname);
  if (pathname === "/iot-os/opcua") return node.opcua ? Response.json(node.opcua(JSON.parse(options.body))) : new Response("", { status: 404 });
  if (options.method === "GET") return Response.json({ rev: String(node.rev), flows: node.flows });
  const { rev, flows } = JSON.parse(options.body);
  if (rev !== String(node.rev)) return new Response("", { status: 409 });
  if (!node.keep) node.flows = flows;
  node.rev++;
  return Response.json({ rev: String(node.rev) });
};

// One request to the manager: `post(server, "/provision", body)` answers { status, body }.
function request(server, { method = "POST", url = "/test", body = "", headers = { authorization: "Bearer " + TOKEN } } = {}) {
  return new Promise((resolve, reject) => {
    const req = http.request({ host: "127.0.0.1", port: server.address().port, path: url, method, headers }, (res) => {
      let text = "";
      res.setEncoding("utf8");
      res.on("data", (d) => (text += d));
      res.on("end", () => resolve({ status: res.statusCode, headers: res.headers, body: text ? JSON.parse(text) : null }));
    });
    req.on("error", reject);
    req.end(body);
  });
}
const post = (server, url, body) => request(server, { url, body: JSON.stringify(body) });

let next = 0;
// A tenant as the API describes it, with the names of its containers.
function tenant() {
  const uuid = `10000000-0000-4000-8000-${String(++next).padStart(12, "0")}`;
  return { uuid, listen_port: 20000 + next, ingress_admin_password: ADMIN_PASSWORD, runtime_token: "runtime-token" };
}

module.exports = {
  ADMIN_PASSWORD, TOKEN, broker, connections, container, failOnce, owners, post, request, root, runtime, state, tenant,
  dockerCalls: () => lines("docker.log").map((line) => JSON.parse(line)),
  opensslCalls: () => lines("openssl.log"),
  refuseChownOnce: (pattern) => (refuseChown = pattern),
  tearWriteOnce: (pattern) => (tear = pattern),
  setVendor: (answer) => (vendor = answer),
  cleanUp: () => fs.rmSync(root, { recursive: true, force: true }),
};
