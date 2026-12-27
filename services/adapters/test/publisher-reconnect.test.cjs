// The Publisher node on the real MQTT client, whose connection drops while a reading waits
// for its acknowledgement. The broker is in memory and speaks MQTT over a stream pair.
const { test } = require("node:test");
const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const fs = require("node:fs");
const { createRequire } = require("node:module");
const os = require("node:os");
const path = require("node:path");
const { duplexPair } = require("node:stream");
const mqtt = require("mqtt");
const packets = createRequire(require.resolve("mqtt"))("mqtt-packet");
const sparkplug = require("../lib/sparkplug.cjs");

// Each session's messages, as "<kind> <seq>".
const sessions = [];
let drop = null; // the next message of this kind is lost with its connection
function broker() {
  const seen = [];
  sessions.push(seen);
  const [client, server] = duplexPair();
  const parser = packets.parser();
  const answer = (packet) => server.write(packets.generate(packet));
  server.on("data", (bytes) => parser.parse(bytes));
  server.on("error", () => {});
  parser.on("packet", (packet) => {
    if (packet.cmd === "connect") return answer({ cmd: "connack", returnCode: 0, sessionPresent: false });
    if (packet.cmd === "subscribe") return answer({ cmd: "suback", messageId: packet.messageId, granted: packet.subscriptions.map(() => 1) });
    if (packet.cmd === "disconnect") return client.destroy();
    if (packet.cmd !== "publish") return;
    const kind = packet.topic.split("/")[2];
    seen.push(`${kind} ${sparkplug.Payload.decode(packet.payload).seq}`);
    if (kind === drop) {
      drop = null;
      return client.destroy();
    }
    answer({ cmd: "puback", messageId: packet.messageId });
  });
  return client;
}
require.cache[require.resolve("mqtt")].exports = { ...mqtt, connect: (url, options) => new mqtt.MqttClient(broker, { ...options, reconnectPeriod: 20 }) };
const nodes = require("./fake-red.cjs");

// Sparkplug B: the edge node's and its devices' births come first in a session. The
// platform refuses data that comes before them, so a reading sent then is lost although
// the publisher took it as published.
test("what was not acknowledged when the connection dropped is sent again after the new births", { timeout: 10000 }, async (t) => {
  const dir = (process.env.IOT_ADAPTER_DATA_DIR = fs.mkdtempSync(path.join(os.tmpdir(), "publisher-")));
  t.after(async () => {
    await new Promise((resolve) => publisher.handlers.close(false, resolve));
    fs.rmSync(dir, { recursive: true, force: true });
  });
  const types = nodes();
  const publisher = new types["iot-adapter-publisher"]({
    adapter_uuid: "30000000-0000-4000-8000-000000000081",
    revision_uuid: "30000000-0000-4000-8000-000000000003",
    upstream: { url: "mqtts://platform.example.com:8883", group_id: "tenant", edge_node_id: "adapter", host_id: "iot-os" },
    bindings: [{ source_device_id: "TRK-1001", installation_uuid: "30000000-0000-4000-8000-000000000004" }],
    credentials_for_test: { username: "publisher", password: "placeholder-password" },
  });
  const feed = (messageId) =>
    new Promise((resolve) => {
      const receivedAt = new Date().toISOString();
      publisher.handlers.input({ decoded: [{ sourceDeviceId: "TRK-1001", observedAt: receivedAt, messageId, metrics: [{ name: "temperature", datatype: "Double", value: 1 }] }], inputs: [{ receivedAt, source: "mqtt" }] }, () => {}, resolve);
    });
  while (!sessions[0]?.length) await new Promise((resolve) => setTimeout(resolve, 5));
  await feed(crypto.randomUUID());
  assert.deepEqual(sessions, [["NBIRTH 0", "DBIRTH 1", "DDATA 2"]]);

  drop = "DDATA";
  await feed(crypto.randomUUID());
  assert.deepEqual(sessions, [["NBIRTH 0", "DBIRTH 1", "DDATA 2", "DDATA 3"], ["NBIRTH 0", "DBIRTH 1", "DDATA 2"]]);
});
