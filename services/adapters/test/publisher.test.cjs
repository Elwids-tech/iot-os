const { test } = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const http = require("node:http");
const os = require("node:os");
const path = require("node:path");
const { EventEmitter } = require("node:events");
const sparkplug = require("../lib/sparkplug.cjs");

// The platform broker: every publish is acknowledged and recorded, decoded.
const published = [];
const clients = [];
require.cache[require.resolve("mqtt")] = {
  loaded: true,
  exports: {
    connect(url, options) {
      const client = new EventEmitter();
      clients.push(client);
      client.connected = false;
      client.options = options;
      client.subscribe = () => {};
      client.publish = (topic, payload, _options, callback) => {
        const decoded = sparkplug.Payload.decode(payload);
        published.push({ topic, metrics: decoded.metrics.map((m) => m.name).sort(), historical: decoded.metrics.some((m) => m.isHistorical), seq: Number(decoded.seq), uuid: decoded.uuid || null, body: decoded.body?.length ? JSON.parse(Buffer.from(decoded.body).toString()) : null });
        callback?.();
      };
      client.end = (_force, _options, done) => done?.();
      setImmediate(() => {
        client.connected = true;
        client.emit("connect");
      });
      return client;
    },
  },
};
const nodes = require("./fake-red.cjs");

const ADAPTER = "30000000-0000-4000-8000-000000000001";
const config = {
  adapter_uuid: ADAPTER,
  revision_uuid: "30000000-0000-4000-8000-000000000003",
  upstream: { url: "mqtts://platform.example.com:8883", group_id: "tenant", edge_node_id: "adapter", host_id: "iot-os" },
  bindings: [{ source_device_id: "TRK-1001", installation_uuid: "30000000-0000-4000-8000-000000000004" }],
  retention_days: 30,
  credentials_for_test: { username: "publisher", password: "placeholder-password" },
};
const tick = () => new Promise((resolve) => setImmediate(resolve));
const record = (...names) => ({
  sourceDeviceId: "TRK-1001",
  observedAt: new Date().toISOString(),
  metrics: names.map((name) => ({ name, datatype: "Double", value: 1 })),
});
const feed = (publisher, ...decoded) =>
  new Promise((resolve) => publisher.handlers.input({ decoded, inputs: [{ receivedAt: new Date().toISOString(), source: "poll" }] }, () => {}, resolve));
const births = (from) => published.slice(from).filter((p) => p.topic.includes("/DBIRTH/"));

// A polled record without one reading, then one with it, both within the store's
// 30 s write interval. The process then dies without closing (a device activation
// redeploys the adapter; a crash skips the close). The restarted publisher must not
// announce the source with fewer metrics than it already had: on the pilot that
// partial birth put the activated device in review (ADR-025).
test("a source's birth never loses metrics across a publisher restart", async (t) => {
  process.env.IOT_ADAPTER_DATA_DIR = fs.mkdtempSync(path.join(os.tmpdir(), "publisher-"));
  t.after(() => fs.rmSync(process.env.IOT_ADAPTER_DATA_DIR, { recursive: true, force: true }));
  const types = nodes();
  const before = new types["iot-adapter-publisher"](config);
  await tick();
  await feed(before, record("battery", "temperature"));
  await feed(before, record("battery", "rssi", "temperature"));
  assert.deepEqual(births(0).map((b) => b.metrics), [["battery", "temperature"], ["battery", "rssi", "temperature"]]);

  const restarted = published.length;
  const after = new types["iot-adapter-publisher"](config);
  await tick();
  await tick();
  await feed(after, record("temperature"));
  assert.deepEqual(births(restarted).map((b) => b.metrics), [["battery", "rssi", "temperature"]]);
  assert.ok(published.slice(restarted).some((p) => p.topic.includes("/DDATA/")), "the record is still published");
  await new Promise((resolve) => after.handlers.close(false, resolve));
});

// A polled tracker reports hourly to daily. After an adapter restart or a platform
// deploy the publisher must announce every source it knows, or the platform treats
// each one as offline until its next reading (pilot, 2026-10-30, ADR-027). It does
// so when it connects, when the platform asks for a rebirth, and when the platform's
// host comes back online.
test("a restarted publisher announces every known source on connect, rebirth and host online", async (t) => {
  process.env.IOT_ADAPTER_DATA_DIR = fs.mkdtempSync(path.join(os.tmpdir(), "publisher-"));
  t.after(() => fs.rmSync(process.env.IOT_ADAPTER_DATA_DIR, { recursive: true, force: true }));
  const settings = { ...config, adapter_uuid: "30000000-0000-4000-8000-000000000011", bindings: [] };
  const announced = (from) =>
    published
      .slice(from)
      .filter((p) => p.topic.includes("/DBIRTH/"))
      .map((p) => p.topic)
      .sort();
  const types = nodes();
  const first = published.length;
  const before = new types["iot-adapter-publisher"](settings);
  await tick();
  await feed(before, record("battery"), { ...record("battery", "latitude"), sourceDeviceId: "TRK-2002" });
  const sources = announced(first);
  assert.equal(sources.length, 2);
  await new Promise((resolve) => before.handlers.close(false, resolve));
  assert.ok(fs.existsSync(path.join(process.env.IOT_ADAPTER_DATA_DIR, `births-${settings.adapter_uuid}.json`)));

  const restarted = published.length;
  const after = new types["iot-adapter-publisher"](settings);
  await tick();
  await tick();
  assert.deepEqual(announced(restarted), sources, "on connect");
  const client = clients.at(-1);
  for (const [trigger, topic, payload] of [
    ["Node Control/Rebirth", "spBv1.0/tenant/NCMD/adapter", sparkplug.encode(0, [sparkplug.metric("Node Control/Rebirth", "Boolean", true)])],
    ["host STATE online", "spBv1.0/STATE/iot-os", Buffer.from(JSON.stringify({ online: true, timestamp: Date.now() }))],
  ]) {
    const from = published.length;
    client.emit("message", topic, payload);
    assert.ok(published.slice(from)[0]?.topic.includes("/NBIRTH/"), `${trigger}: NBIRTH first`);
    assert.deepEqual(announced(from), sources, trigger);
  }
  await new Promise((resolve) => after.handlers.close(false, resolve));
});

// Spec 038: an OPC UA source's rhythm read is stamped with the server's clock and its
// change reports with the device's. A device clock a few seconds behind the server must
// not turn the change that follows a rhythm read into history, or it never becomes the
// current value (seen on the local stack after a server restart).
test("a change report behind the last rhythm read is still the current value", async (t) => {
  process.env.IOT_ADAPTER_DATA_DIR = fs.mkdtempSync(path.join(os.tmpdir(), "publisher-"));
  t.after(() => fs.rmSync(process.env.IOT_ADAPTER_DATA_DIR, { recursive: true, force: true }));
  const types = nodes();
  const publisher = new types["iot-adapter-publisher"]({ ...config, adapter_uuid: "30000000-0000-4000-8000-000000000021" });
  await tick();
  // An hour ago: readings older than the retention (30 days here) are not published.
  const start = Date.now() - 3_600_000;
  const at = (seconds, extra = {}) => ({ ...record("temperature"), observedAt: new Date(start + seconds * 1000).toISOString(), ...extra });
  const data = (from) => published.slice(from).filter((p) => p.topic.includes("/DDATA/")).map((p) => p.historical);
  const from = published.length;
  await feed(publisher, at(51, { timestampSource: "server" }));
  await feed(publisher, at(47, { timestampSource: "source" }));
  await feed(publisher, at(40, { timestampSource: "source" }));
  await feed(publisher, at(30, { timestampSource: "server" }));
  assert.deepEqual(data(from), [false, false, true, true]);
  await new Promise((resolve) => publisher.handlers.close(false, resolve));
});

// A device command for a device this adapter publishes is answered once with a
// command-result.v1, as the body of a data message for that device (spec 040). This
// runtime collects nothing here, so the answer is that there is no connection; the
// write itself is tested in opcua-write.test.cjs.
test("a device command is answered with one result for its device, and only when it can be", async (t) => {
  const crypto = require("node:crypto");
  const { assertConforms } = require("./contract-check.cjs");
  process.env.IOT_ADAPTER_DATA_DIR = fs.mkdtempSync(path.join(os.tmpdir(), "publisher-"));
  t.after(() => fs.rmSync(process.env.IOT_ADAPTER_DATA_DIR, { recursive: true, force: true }));
  const types = nodes();
  const publisher = new types["iot-adapter-publisher"](config);
  await tick();
  const client = clients.at(-1);
  const device = "src-" + crypto.createHash("sha256").update("TRK-1001").digest("hex").slice(0, 32);
  const command = (id, { uuid = "5b1f8a52-7f0c-4c55-9a4e-2f6d0c1e7a10", timestamp = Date.now() } = {}) =>
    client.emit("message", `spBv1.0/tenant/DCMD/adapter/${id}`, Buffer.from(sparkplug.Payload.encode(sparkplug.Payload.create({ timestamp, ...(uuid ? { uuid } : {}), metrics: [{ name: "temperature_setpoint", datatype: 10, doubleValue: 23 }] })).finish()));
  const results = (from) => published.slice(from).filter((p) => p.uuid === "command.result.v1");
  const settle = async () => {
    for (let i = 0; i < 5; i++) await tick();
  };

  // Before the device is announced nothing is answered: the platform knows no such device.
  let from = published.length;
  command(device);
  await settle();
  assert.deepEqual(results(from), []);
  await feed(publisher, { ...record("temperature_setpoint"), sourceDeviceId: "TRK-1001" });

  from = published.length;
  command(device);
  await settle();
  const [result] = results(from);
  assert.equal(results(from).length, 1);
  assert.equal(result.topic, `spBv1.0/tenant/DDATA/adapter/${device}`);
  assert.deepEqual(result.metrics, []);
  assertConforms("command-result.v1", result.body);
  assert.deepEqual([result.body.command_uuid, result.body.outcome, result.body.reason, result.body.status], ["5b1f8a52-7f0c-4c55-9a4e-2f6d0c1e7a10", "refused", "no_connection", null]);
  // It takes the next sequence number, as any data message does.
  assert.equal(result.seq, (published[published.indexOf(result) - 1].seq + 1) % 256);

  // A device this adapter does not publish, a command without an id and a late one
  // are not answered, and so never written.
  from = published.length;
  command("src-" + "0".repeat(32));
  command(device, { uuid: null });
  command(device, { timestamp: Date.now() - 60_000 });
  client.emit("message", `spBv1.0/tenant/DCMD/adapter/${device}`, Buffer.from("not a payload"));
  await settle();
  assert.deepEqual(results(from), []);
  await new Promise((resolve) => publisher.handlers.close(false, resolve));
});

// A device chooses its sourceDeviceId, so one that keeps changing (a timestamp, a
// counter) must leave nothing behind once the adapter holds its 1,000 sources.
test("a source past the discovery capacity is refused before anything about it is kept", async (t) => {
  const dir = (process.env.IOT_ADAPTER_DATA_DIR = fs.mkdtempSync(path.join(os.tmpdir(), "publisher-")));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const settings = { ...config, adapter_uuid: "30000000-0000-4000-8000-000000000041", bindings: [] };
  const born = Object.fromEntries(Array.from({ length: 1000 }, (_, i) => ["src-" + i, { metrics: [], names: "[]" }]));
  fs.writeFileSync(path.join(dir, `births-${settings.adapter_uuid}.json`), JSON.stringify(born));
  const types = nodes();
  const publisher = new types["iot-adapter-publisher"](settings);
  await tick();
  await feed(publisher, { ...record("temperature"), sourceDeviceId: "TRK-9001" });
  assert.deepEqual(JSON.parse(fs.readFileSync(path.join(dir, `observed-${settings.adapter_uuid}.json`), "utf8")), {});
  const reports = publisher.sent.map((message) => message.payload);
  assert.deepEqual(reports.filter((p) => p.kind === "sample"), []);
  assert.ok(reports.some((p) => p.message === "Adapter discovery capacity reached"));
  await new Promise((resolve) => publisher.handlers.close(false, resolve));
});

// A retained message is preview evidence and is never published, so it is not what a
// later reading is history against, and it leaves no state for its source.
test("a retained message leaves no observation time behind", async (t) => {
  const dir = (process.env.IOT_ADAPTER_DATA_DIR = fs.mkdtempSync(path.join(os.tmpdir(), "publisher-")));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const settings = { ...config, adapter_uuid: "30000000-0000-4000-8000-000000000051" };
  const types = nodes();
  const publisher = new types["iot-adapter-publisher"](settings);
  await tick();
  await new Promise((resolve) => publisher.handlers.input({ decoded: [record("temperature")], inputs: [{ receivedAt: new Date().toISOString(), source: "mqtt", retained: true }] }, () => {}, resolve));
  assert.deepEqual(JSON.parse(fs.readFileSync(path.join(dir, `observed-${settings.adapter_uuid}.json`), "utf8")), {});
  await new Promise((resolve) => publisher.handlers.close(false, resolve));
});

// A retained message is never published, so it does not count as a source. It is
// previewed, and the Reporter keeps each new source it previews, so retained ids have
// a limit of their own, which must not cost a live device its place.
test("retained messages are previewed up to a limit and never cost a live device its place", async (t) => {
  const dir = (process.env.IOT_ADAPTER_DATA_DIR = fs.mkdtempSync(path.join(os.tmpdir(), "publisher-")));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const settings = { ...config, adapter_uuid: "30000000-0000-4000-8000-000000000061" };
  const types = nodes();
  const publisher = new types["iot-adapter-publisher"](settings);
  await tick();
  const retained = (ids) =>
    new Promise((resolve) => publisher.handlers.input({ decoded: ids.map((sourceDeviceId) => ({ ...record("temperature"), sourceDeviceId })), inputs: [{ receivedAt: new Date().toISOString(), source: "mqtt", retained: true }] }, () => {}, resolve));
  const previewed = () => publisher.sent.map((message) => message.payload).filter((p) => p.kind === "sample").length;
  await retained(Array.from({ length: 1200 }, (_, i) => "OLD-" + i));
  assert.equal(previewed(), 1000);
  // TRK-1001 is activated, and its id was not among the retained ones.
  const from = published.length;
  await feed(publisher, record("temperature"));
  assert.ok(published.slice(from).some((p) => p.topic.includes("/DDATA/")), "the activated device is published");
  // So is a live device that is only being discovered.
  const before = published.length;
  await feed(publisher, { ...record("temperature"), sourceDeviceId: "TRK-9999" });
  assert.equal(births(before).length, 1);
  assert.equal(previewed(), 1002);
  // One already previewed from a retained message is previewed again.
  await retained(["OLD-0"]);
  assert.equal(previewed(), 1003);
  await new Promise((resolve) => publisher.handlers.close(false, resolve));
});

// A poll run moves its cursor on once its page is settled, so a result that was not
// published has to be in the run's failures: here the disk takes no new birth.
test("a result that could not be published counts as failed, and the rest of its page goes out", async (t) => {
  const saved = process.env.IOT_ADAPTER_ALLOW_PRIVATE_BROKERS;
  process.env.IOT_ADAPTER_ALLOW_PRIVATE_BROKERS = "true";
  const dir = (process.env.IOT_ADAPTER_DATA_DIR = fs.mkdtempSync(path.join(os.tmpdir(), "publisher-")));
  const vendor = http.createServer((req, res) => res.end(JSON.stringify({ data: [{}, {}, {}, {}], maxDate: "c1" })));
  await new Promise((resolve) => vendor.listen(0, "127.0.0.1", resolve));
  t.after(() => {
    saved === undefined ? delete process.env.IOT_ADAPTER_ALLOW_PRIVATE_BROKERS : (process.env.IOT_ADAPTER_ALLOW_PRIVATE_BROKERS = saved);
    vendor.closeAllConnections();
    vendor.close();
    fs.rmSync(dir, { recursive: true, force: true });
  });
  const until = async (find) => {
    for (;;) {
      const found = find();
      if (found) return found;
      await new Promise((resolve) => setTimeout(resolve, 5));
    }
  };
  const settings = { ...config, adapter_uuid: "30000000-0000-4000-8000-000000000071" };
  const types = nodes();
  const publisher = new types["iot-adapter-publisher"](settings);
  await tick();
  await feed(publisher, record("temperature"));
  const source = new types["iot-adapter-source"]({
    adapter_uuid: settings.adapter_uuid,
    revision_uuid: settings.revision_uuid,
    source: { type: "poll", interval_seconds: 0.05, request: { method: "GET", url: `http://127.0.0.1:${vendor.address().port}/history` }, records: "/data", cursor: { kind: "timestamp", pointer: "/maxDate" } },
    cursor: { generation: 1 },
  });
  const page = await until(() => source.sent.find(([message]) => message)?.[0]);
  const write = fs.writeFileSync;
  t.mock.method(fs, "writeFileSync", (file, ...rest) => {
    if (String(file).includes("births-")) throw Object.assign(Error("no space left on device"), { code: "ENOSPC" });
    return write(file, ...rest);
  });
  const from = published.length;
  const unknown = { ...record("temperature"), sourceDeviceId: "TRK-3003" };
  await new Promise((resolve) => publisher.handlers.input({ ...page, decoded: [record("temperature"), unknown, unknown, record("temperature")] }, () => {}, resolve));
  const run = await until(() => source.sent.map(([, message]) => message?.payload).find((p) => p?.kind === "poll_run"));
  source.handlers.close();
  t.mock.restoreAll();
  assert.deepEqual([run.records, run.published, run.failed], [4, 2, 2]);
  assert.deepEqual(published.slice(from).map((p) => p.topic.split("/")[2]), ["DDATA", "DDATA"]);
  assert.ok(publisher.sent.some(({ payload }) => payload.message === "Managed publisher rejected a message"));
  await new Promise((resolve) => publisher.handlers.close(false, resolve));
});
