const { test } = require("node:test");
const assert = require("node:assert/strict");
const http = require("node:http");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { execFileSync, spawnSync } = require("node:child_process");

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

test("a request over 8 MiB is refused, however far over, and the next one is answered", async (t) => {
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  t.after(() => server.close());
  const { port } = server.address();
  // Answered while the caller was still sending, some of these ended in a reset instead.
  for (const megabytes of [8, 9, 9, 9, 9, 10, 10, 10, 12, 12, 16]) {
    const answer = await send(port, "/test", [Buffer.alloc(megabytes * 1024 * 1024 + 1, 32)]);
    assert.deepEqual([answer.status, answer.body.error], [422, "Request too large"]);
  }
  assert.deepEqual((await send(port, "/test", ["{}"])).body, { error: "Provide 1 to 10 test fixtures" });
});

test("only the bearer token opens the manager, and a refused request does nothing", async (t) => {
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  t.after(() => server.close());
  const base = `http://127.0.0.1:${server.address().port}`;
  const uuid = "30000000-0000-4000-8000-000000000009";
  const body = JSON.stringify({ tenant: { uuid, listen_port: 20001, ingress_admin_password: "x".repeat(40) } });
  const refused = ["", TOKEN, "Bearer", "Bearer ", "Basic " + TOKEN, "Bearer " + TOKEN.slice(1), "Bearer " + TOKEN + "x", "Bearer " + TOKEN.slice(0, -1) + "y", "Bearer " + "é".repeat(20)];
  for (const authorization of refused) {
    for (const [path, content] of [["/provision", body], ["/opcua/browse", "{}"], ["/unknown", "{}"], ["/test", Buffer.alloc(20 * 1024 * 1024, 32)]]) {
      const answer = await fetch(base + path, { method: "POST", headers: authorization ? { authorization } : {}, body: content });
      assert.deepEqual([answer.status, await answer.text()], [401, ""], `${path} with "${authorization}"`);
    }
  }
  assert.equal((await fetch(base + "/provision")).status, 401);
  assert.equal((await fetch(base + "/health", { method: "POST" })).status, 401);
  assert.equal(fs.existsSync(path.join(state, uuid)), false);
});

test("a request that is not a known operation is refused", async (t) => {
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  t.after(() => server.close());
  const { port } = server.address();
  assert.equal((await fetch(`http://127.0.0.1:${port}/test`, { headers: { authorization: "Bearer " + TOKEN } })).status, 405);
  assert.deepEqual(await send(port, "/unknown", ["{}"]), { status: 422, body: { error: "Unknown manager operation" } });
  assert.deepEqual(await send(port, "/provision", ['{"tenant":{"uuid":"x"}}']), { status: 422, body: { error: "Invalid resource identifier" } });
  const broken = await send(port, "/provision", ["{"]);
  assert.equal(broken.status, 422);
  assert.match(broken.body.error, /JSON/);
});

test("a manager without its token does not start, and answers nobody", () => {
  const manager = path.join(__dirname, "..", "manager.cjs");
  for (const token of ["", "short"]) {
    const { status, stderr } = spawnSync(process.execPath, [manager], { encoding: "utf8", timeout: 20000, env: { ...process.env, IOT_ADAPTER_MANAGER_TOKEN: token } });
    assert.equal(status, 1);
    assert.match(stderr, /A manager bearer token of at least 32 characters is required/);
  }
  const ask = `const { server } = require(${JSON.stringify(manager)});
    server.listen(0, "127.0.0.1", async () => {
      const base = "http://127.0.0.1:" + server.address().port;
      const health = await fetch(base + "/health");
      const post = await fetch(base + "/test", { method: "POST", headers: { authorization: "Bearer " }, body: "{}" });
      console.log(health.status, post.status);
      process.exit(0);
    });`;
  const { stdout } = spawnSync(process.execPath, ["-e", ask], { encoding: "utf8", timeout: 20000, env: { ...process.env, IOT_ADAPTER_MANAGER_TOKEN: "" } });
  assert.equal(stdout, "503 401\n");
});

test("decoder fixtures pass or fail each on its own, by the output or error they expect", async (t) => {
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  t.after(() => server.close());
  const { port } = server.address();
  const run = async (fixtures, change = {}) =>
    (await send(port, "/test", [JSON.stringify({ code: "function decode(input) { if (!input.payload.t) throw Error('no reading'); return { sourceDeviceId: 'a', metrics: [{ name: 't', value: input.payload.t }] }; }", profile: { parameters: [{ key: "t", data_type: "number", uuid: "p1" }] }, fixtures, ...change })])).body;
  const { valid, results } = await run([
    { payload: { t: 1 }, expected: [{ name: "t", value: 1 }] },
    { payload_base64: Buffer.from('{"t":2}').toString("base64"), source: "webhook" },
    { payload: {}, expect_error: true },
  ]);
  assert.equal(valid, true, JSON.stringify(results));
  assert.deepEqual(results.map((r) => [r.passed, r.output?.metrics[0].value, r.error]), [[true, 1, undefined], [true, 2, undefined], [true, undefined, "no reading"]]);
  const wrong = await run([{ payload: { t: 1 }, expected: [{ name: "t", value: 2 }] }, { payload: { t: 1 }, expect_error: true }, { payload: {} }]);
  assert.deepEqual([wrong.valid, ...wrong.results.map((r) => r.passed)], [false, false, false, false]);
  // Only errors is not a decoder that works.
  assert.equal((await run([{ payload: {}, expect_error: true }])).valid, false);
  assert.deepEqual(await run(Array(11).fill({ payload: { t: 1 } })), { error: "Provide 1 to 10 test fixtures" });

  // Four at a time, and the fifth is told to wait; afterwards there is room again.
  const all = await Promise.all(Array.from({ length: 5 }, () => run([{ payload: { t: 1 } }], { code: "function decode() { while (true); }" })));
  assert.equal(all.filter((answer) => answer.error === "Decoder test capacity reached").length, 1);
  assert.equal((await run([{ payload: { t: 1 } }])).valid, true);
});

test("Fetch now refuses settings that are not valid and gives its place back", async (t) => {
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  t.after(() => server.close());
  const { port } = server.address();
  for (let i = 0; i < 6; i++) {
    const answer = await send(port, "/poll-test", [JSON.stringify({ source: { url: "http://127.0.0.1/", method: "GET", token: "do-not-echo" } })]);
    assert.equal(answer.status, 422);
    assert.doesNotMatch(answer.body.error, /capacity|do-not-echo/);
  }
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
