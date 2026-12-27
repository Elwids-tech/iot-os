const { test } = require("node:test");
const assert = require("node:assert/strict");
const http = require("node:http");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { execFileSync } = require("node:child_process");

const state = fs.mkdtempSync(path.join(os.tmpdir(), "manager-"));
process.env.IOT_ADAPTER_STATE_DIR = state;
const TOKEN = "manager-token-".padEnd(40, "x");
process.env.IOT_ADAPTER_MANAGER_TOKEN = TOKEN;
const { server, checkCertificates, ensureContainer, readRoutes } = require("../manager.cjs");

// Sends a body in the given pieces, each one read by the manager before the next goes.
function send(port, path, pieces) {
  return new Promise((resolve, reject) => {
    const req = http.request({ host: "127.0.0.1", port, path, method: "POST", headers: { authorization: "Bearer " + TOKEN } }, (res) => {
      let text = "";
      res.setEncoding("utf8");
      res.on("data", (d) => (text += d));
      res.on("end", () => resolve({ status: res.statusCode, body: JSON.parse(text) }));
    });
    req.on("error", reject);
    req.setNoDelay(true);
    const next = (i) => {
      if (i === pieces.length - 1) return req.end(pieces[i]);
      req.write(pieces[i]);
      setTimeout(next, 50, i + 1);
    };
    next(0);
  });
}

test("a character split between two chunks of a request arrives whole", async (t) => {
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  t.after(() => server.close());
  const body = Buffer.from(
    JSON.stringify({
      code: "function decode(input) { return { sourceDeviceId: input.payload.serial, metrics: [{ name: 'temperature', value: 1 }] }; }",
      profile: { parameters: [{ key: "temperature", data_type: "number", uuid: "p1" }] },
      fixtures: [{ payload: { serial: "Kühlraum °C" } }],
    }),
  );
  // Both cuts fall inside a two-byte character.
  const first = body.indexOf("ü") + 1;
  const second = body.indexOf("°") + 1;
  const answer = await send(server.address().port, "/test", [body.subarray(0, first), body.subarray(first, second), body.subarray(second)]);
  assert.equal(answer.status, 200);
  assert.equal(answer.body.results[0].output?.sourceDeviceId, "Kühlraum °C", JSON.stringify(answer.body));
});

test("a request over 8 MiB is refused", async (t) => {
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  t.after(() => server.close());
  const answer = await send(server.address().port, "/test", [Buffer.alloc(8 * 1024 * 1024 + 1, 32)]);
  assert.equal(answer.status, 422);
  assert.equal(answer.body.error, "Request too large");
});

// Writes a self-signed certificate that expires in `days`, as a tenant's CA or broker certificate.
function certificate(file, days) {
  fs.mkdirSync(path.dirname(file), { recursive: true });
  execFileSync("openssl", ["req", "-x509", "-newkey", "rsa:2048", "-nodes", "-keyout", file + ".key", "-out", file, "-days", String(days), "-subj", "/CN=test"], { stdio: "ignore" });
}

test("a tenant certificate close to expiry is logged and counted on /health; the others are not", async (t) => {
  const tenant = "30000000-0000-4000-8000-000000000002";
  const tls = path.join(state, tenant, "tls");
  certificate(path.join(tls, "ca.crt"), 365);
  certificate(path.join(tls, "server.crt"), 10);
  fs.mkdirSync(path.join(state, "webhooks"), { recursive: true });
  const logged = t.mock.method(console, "warn", () => {});
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  t.after(() => server.close());
  const health = async () => (await fetch(`http://127.0.0.1:${server.address().port}/health`)).json();

  const found = await checkCertificates();
  assert.deepEqual(found.map((c) => [c.tenant, c.certificate]), [[tenant, "broker"]]);
  assert.equal(logged.mock.callCount(), 1);
  assert.match(logged.mock.calls[0].arguments[0], new RegExp(tenant + ".*broker certificate expires"));
  assert.deepEqual(await health(), { ready: true, expiring_certificates: 1 });

  certificate(path.join(tls, "server.crt"), 365);
  assert.deepEqual(await checkCertificates(), []);
  assert.deepEqual(await health(), { ready: true, expiring_certificates: 0 });
});

// Every compose service rotates its logs; a tenant's containers, which the manager runs
// itself, would otherwise fill the disk every tenant shares.
test("a tenant container is run with rotated logs", async (t) => {
  const bin = fs.mkdtempSync(path.join(os.tmpdir(), "docker-"));
  const calls = path.join(bin, "calls");
  // A docker that has no such container yet and records what it is asked to run.
  fs.writeFileSync(path.join(bin, "docker"), `#!/bin/sh\n[ "$1" = inspect ] && exit 1\necho "$*" >> "${calls}"\n`, { mode: 0o755 });
  const previous = process.env.PATH;
  process.env.PATH = bin + path.delimiter + previous;
  t.after(() => (process.env.PATH = previous));
  await ensureContainer("adapter-test-mqtt", ["--memory", "256m", "example/image"], {});
  assert.match(fs.readFileSync(calls, "utf8"), /^run -d --name adapter-test-mqtt .* --log-driver json-file --log-opt max-size=10m --log-opt max-file=3 --memory 256m example\/image$/m);
});

test("routes that cannot be read are not taken to be none", async () => {
  const file = path.join(state, "webhooks", "routes.json");
  fs.rmSync(file, { recursive: true, force: true });
  assert.deepEqual((await readRoutes()).routes, {});
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, '{"routes":');
  await assert.rejects(readRoutes(), { status: 503 });
  fs.rmSync(file);
});
