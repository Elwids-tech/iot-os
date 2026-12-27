// Writing a command to a building's server (spec 040, ADR-056): what the map lets be
// sent, the node confirmed before the write, the server's answer as a reason, the rate
// limit, and a command id answered once. A stub session first; then the simulated
// building, where a write is seen in the simulator's own state.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { after, before, describe, test } = require("node:test");
const { DataType, StatusCodes } = require("node-opcua-client");
const { ConnectionFailed } = require("../lib/opcua/session.cjs");
const { Sources } = require("../lib/opcua/source.cjs");
const { Bucket, Writer, coerce, mapRefusal, reasonOf, writePoint } = require("../lib/opcua/write.cjs");
const { assertConforms } = require("./contract-check.cjs");
const { live, start } = require("./opcua-simulator.cjs");

const NS = "urn:example:bms:example-tower";
const BOX = "Example Campus/Example Tower/L03/L03-Z2/L03-VAV-2";
const COMMAND = "5b1f8a52-7f0c-4c55-9a4e-2f6d0c1e7a10";
const fixture = () => JSON.parse(fs.readFileSync(path.resolve(__dirname, "../../../contracts/pointmaps/v1/point-map.v1.fixture.json"), "utf8"));
const conforms = (result) => assertConforms("command-result.v1", { command_uuid: COMMAND, ...result, at: new Date().toISOString() });

// A map of one box found by its path of names, with a setpoint, a mode and a switch.
const reading = (key, data_type, command, extra = {}) => ({ key, name: key, data_type, unit: null, report: { sample_ms: 10000, deadband: { kind: "none", value: 0 } }, command, address: { relative_path: [{ namespace_uri: NS, name: key }] }, ...extra });
const map = () => ({
  version: 1,
  protocol: "opcua",
  rhythm_seconds: 300,
  readings: [
    reading("setpoint", "number", { limits: [18, 26], state_key: "setpoint" }),
    reading("mode", "state", { states: [0, 2], state_key: "mode" }),
    reading("enable", "boolean", { state_key: "enable" }),
    reading("temperature", "number", undefined),
    reading("scaled", "number", { limits: [0, 10], state_key: "scaled" }, { scale: 0.1 }),
  ],
  equipment: [{ source_id: "box", display_name: "Box", address: { namespace_uri: NS, path: [{ namespace_uri: NS, name: "Box" }] } }],
});

// A session that finds every name, lets everything be written and records the writes.
function stub({ found = () => true, level = 3, dataType = DataType.Double, answer = StatusCodes.Good } = {}) {
  const writes = [];
  const good = { isGood: () => true };
  return {
    writes,
    namespaces: ["http://opcfoundation.org/UA/", NS],
    limits: {},
    session: {
      translateBrowsePath: async (paths) => paths.map((p) => {
        const name = p.relativePath.elements.at(-1).targetName.name;
        return found(name) ? { statusCode: good, targets: [{ targetId: `node:${name}` }] } : { statusCode: { isGood: () => false }, targets: [] };
      }),
      read: async (items) => items.map(() => ({ statusCode: good, value: { value: level } })),
      getBuiltInDataType: async () => dataType,
      write: async (item) => {
        writes.push({ node: item.nodeId, dataType: item.value.value.dataType, value: item.value.value.value });
        return answer;
      },
    },
    async close() {
      this.closed = true;
    },
  };
}

test("what the map lets be sent is checked before the server is asked", () => {
  const { readings } = map();
  const [setpoint, mode, enable, temperature, scaled] = readings;
  assert.equal(mapRefusal(setpoint, 23), null);
  assert.equal(mapRefusal(setpoint, 18), null);
  assert.equal(mapRefusal(setpoint, 26.5).reason, "out_of_range");
  assert.equal(mapRefusal(setpoint, "23").reason, "wrong_type");
  assert.equal(mapRefusal(setpoint, Number.NaN).reason, "wrong_type");
  assert.equal(mapRefusal(mode, 2), null);
  assert.equal(mapRefusal(mode, 1).reason, "out_of_range");
  assert.equal(mapRefusal(mode, 0.5).reason, "wrong_type");
  assert.equal(mapRefusal(enable, false), null);
  assert.equal(mapRefusal(enable, 1).reason, "wrong_type");
  assert.equal(mapRefusal(temperature, 21).reason, "not_allowed");
  assert.equal(mapRefusal(scaled, 5).reason, "not_allowed");
  assert.equal(mapRefusal(undefined, 5).reason, "not_allowed");
});

test("a value is carried as the node's own type, or not at all", () => {
  assert.equal(coerce(DataType.Double, 23.5), 23.5);
  assert.equal(coerce(DataType.Float, 23), 23);
  assert.equal(coerce(DataType.Int32, 2), 2);
  assert.equal(coerce(DataType.Int32, 2.5), undefined);
  assert.equal(coerce(DataType.Byte, 256), undefined);
  assert.equal(coerce(DataType.UInt16, -1), undefined);
  assert.deepEqual(coerce(DataType.Int64, -1), [0xffffffff, 0xffffffff]);
  assert.deepEqual(coerce(DataType.UInt64, 5), [0, 5]);
  assert.equal(coerce(DataType.UInt64, -5), undefined);
  assert.equal(coerce(DataType.Boolean, true), true);
  assert.equal(coerce(DataType.Boolean, 1), undefined);
  assert.equal(coerce(DataType.Double, true), undefined);
  assert.equal(coerce(DataType.String, 5), undefined);
});

test("the server's status becomes one of the fixed reasons", () => {
  assert.equal(reasonOf("BadUserAccessDenied"), "not_allowed");
  assert.equal(reasonOf("BadOutOfRange"), "out_of_range");
  assert.equal(reasonOf("BadTypeMismatch"), "wrong_type");
  assert.equal(reasonOf("BadNotWritable"), "not_writable");
  assert.equal(reasonOf("BadNodeIdUnknown"), "not_found");
  assert.equal(reasonOf("BadSessionIdInvalid"), "no_connection");
  assert.equal(reasonOf("BadInternalError"), "refused");
});

test("a confirmed, writable point is written once with the node's type", async () => {
  const connection = stub();
  const result = await writePoint(connection, map(), "box", "setpoint", 23);
  assert.deepEqual(result, { outcome: "accepted", status: { code: 0, name: "Good" } });
  conforms(result);
  assert.deepEqual(connection.writes, [{ node: "node:setpoint", dataType: DataType.Double, value: 23 }]);
});

test("a 64-bit integer point is written like any other", async () => {
  const unsigned = stub({ dataType: DataType.UInt64 });
  assert.equal((await writePoint(unsigned, map(), "box", "setpoint", 23)).outcome, "accepted");
  const state = stub({ dataType: DataType.Int64 });
  assert.equal((await writePoint(state, map(), "box", "mode", 2)).outcome, "accepted");
  assert.deepEqual([...unsigned.writes, ...state.writes].map((w) => [w.dataType, w.value]), [[DataType.UInt64, [0, 23]], [DataType.Int64, [0, 2]]]);
  assert.equal((await writePoint(stub({ dataType: DataType.Int64 }), map(), "box", "setpoint", 23.5)).reason, "wrong_type");
});

test("nothing is written when the node cannot be confirmed, is not writable or takes another type", async () => {
  const lost = stub({ found: (name) => name !== "setpoint" });
  assert.equal((await writePoint(lost, map(), "box", "setpoint", 23)).reason, "not_found");
  const gone = stub({ found: (name) => name !== "Box" });
  assert.equal((await writePoint(gone, map(), "box", "setpoint", 23)).reason, "not_found");
  assert.equal((await writePoint(stub(), map(), "another box", "setpoint", 23)).reason, "not_found");
  const readOnly = stub({ level: 1 });
  assert.equal((await writePoint(readOnly, map(), "box", "setpoint", 23)).reason, "not_writable");
  const integer = stub({ dataType: DataType.Int32 });
  assert.equal((await writePoint(integer, map(), "box", "setpoint", 23.5)).reason, "wrong_type");
  const outside = stub();
  assert.equal((await writePoint(outside, map(), "box", "setpoint", 30)).reason, "out_of_range");
  const missing = { ...map(), equipment: [{ ...map().equipment[0], missing: ["setpoint"] }] };
  assert.equal((await writePoint(stub(), missing, "box", "setpoint", 23)).reason, "not_found");
  for (const connection of [lost, gone, readOnly, integer, outside]) assert.deepEqual(connection.writes, []);
});

test("the server's refusal is answered with its status", async () => {
  const result = await writePoint(stub({ answer: StatusCodes.BadOutOfRange }), map(), "box", "setpoint", 23);
  assert.deepEqual(result, { outcome: "refused", reason: "out_of_range", status: { code: StatusCodes.BadOutOfRange.value, name: "BadOutOfRange" } });
  conforms(result);
  const denied = await writePoint(stub({ answer: StatusCodes.BadUserAccessDenied }), map(), "box", "setpoint", 23);
  assert.equal(denied.reason, "not_allowed");
  conforms(denied);
});

test("a bucket lets a burst through, refills at its rate and never waits", () => {
  let now = 0;
  const bucket = new Bucket({ perSecond: 10, burst: 20 }, () => now);
  let taken = 0;
  for (let i = 0; i < 30; i++) if (bucket.take()) taken++;
  assert.equal(taken, 20);
  now = 500;
  taken = 0;
  for (let i = 0; i < 30; i++) if (bucket.take()) taken++;
  assert.equal(taken, 5);
  now = 60_000;
  taken = 0;
  for (let i = 0; i < 30; i++) if (bucket.take()) taken++;
  assert.equal(taken, 20);
});

test("a writer refuses over its rate, and answers a command id once", async () => {
  const connection = stub();
  let opened = 0;
  const writer = new Writer({ endpointUrl: "opc.tcp://example.test:4840" }, { rate: { perSecond: 1, burst: 2 }, now: () => 0, connect: async () => (opened++, connection) });
  const id = (n) => `5b1f8a52-7f0c-4c55-9a4e-2f6d0c1e7a${10 + n}`;
  const first = await writer.command(id(0), map(), "box", "setpoint", 23);
  assert.equal(first.outcome, "accepted");
  // The same id again is answered from the record: one write, one token.
  assert.equal(await writer.command(id(0), map(), "box", "setpoint", 23), first);
  assert.equal(connection.writes.length, 1);
  assert.equal((await writer.command(id(1), map(), "box", "setpoint", 24)).outcome, "accepted");
  const limited = await writer.command(id(2), map(), "box", "setpoint", 25);
  assert.deepEqual(limited, { outcome: "refused", reason: "rate_limited", status: null });
  conforms(limited);
  // A value the map refuses costs no token and opens no session.
  assert.equal((await writer.command(id(3), map(), "box", "setpoint", 99)).reason, "out_of_range");
  assert.equal(connection.writes.length, 2);
  assert.equal(opened, 1);
  await writer.close();
});

test("a writer without a write sign-in, or whose sign-in is refused, writes nothing", async () => {
  const none = new Writer(null);
  assert.deepEqual(await none.command(COMMAND, map(), "box", "setpoint", 23), { outcome: "refused", reason: "not_allowed", status: null });
  const refusedSignIn = new Writer({}, { connect: async () => { throw new ConnectionFailed("sign_in_refused"); } });
  assert.equal((await refusedSignIn.command(COMMAND, map(), "box", "setpoint", 23)).reason, "not_allowed");
  const unreachable = new Writer({}, { connect: async () => { throw new ConnectionFailed("unreachable"); } });
  assert.equal((await unreachable.command(COMMAND, map(), "box", "setpoint", 23)).reason, "no_connection");
});

test("a data source this runtime does not collect has no connection to write through", async () => {
  const sources = new Sources({ pkiRoot: os.tmpdir() });
  const result = await sources.command("5f2b8c1e-3c1a-4d8e-9a7b-2c4d6e8f0a1b", COMMAND, "box", "setpoint", 23);
  assert.deepEqual(result, { outcome: "refused", reason: "no_connection", status: null });
  conforms(result);
});

describe("writing to the simulated building", live(), () => {
  const ADAPTER = "7a1c2d3e-4f5a-4b6c-8d7e-9f0a1b2c3d4e";
  const CONNECTION = "5f2b8c1e-3c1a-4d8e-9a7b-2c4d6e8f0a1b";
  const POINT = "L03-VAV-2.temperature_setpoint";
  let sim;
  let sources;
  let pkiRoot;
  let stop;
  let n = 0;
  const seen = [];
  const PROFILE = { parameters: [{ key: "temperature_setpoint", uuid: "30000000-0000-4000-8000-000000000021", data_type: "number", unit: "°C" }] };
  const id = () => `5b1f8a52-7f0c-4c55-9a4e-${String(++n).padStart(12, "0")}`;
  const setpoint = async () => (await sim.values(POINT)).values[POINT].value;
  const body = (write, secrets = {}) => ({
    connection: { uuid: CONNECTION, endpoint_url: sim.url, security_policy: "None", security_mode: "None", identity: "anonymous", server_fingerprint: null },
    secrets,
    private_ranges: [],
    ...(write ? { write } : {}),
  });
  const register = (requestBody, pointMap = fixture()) =>
    new Promise((resolve) => {
      stop = sources.register(ADAPTER, requestBody, pointMap, PROFILE, { result: (decoded) => seen.push(decoded), event() {}, health: (connected) => connected && resolve() });
    });
  const operator = () => body({ identity: "username" }, { write_username: sim.operator.username, write_password: sim.operator.password });

  before(async () => {
    sim = await start();
    pkiRoot = fs.mkdtempSync(path.join(os.tmpdir(), "write-"));
    sources = new Sources({ pkiRoot, allowPrivate: () => true });
  });
  after(async () => {
    await sources?.closeAll();
    await sim?.stop();
    fs.rmSync(pkiRoot, { recursive: true, force: true });
  });

  test("a setpoint written as the operator is in the simulator's state, and is read back at once", async () => {
    await register(operator());
    await sim.write(POINT, 21);
    const from = seen.length;
    const started = Date.now();
    const result = await sources.command(ADAPTER, id(), BOX, "temperature_setpoint", 23.5);
    assert.deepEqual(result, { outcome: "accepted", status: { code: 0, name: "Good" } });
    assert.equal(await setpoint(), 23.5);
    // The map samples the setpoint every 10 seconds; the read-back does not wait for that.
    const reported = () => seen.slice(from).some((r) => r.sourceDeviceId === BOX && r.metrics.some((m) => m.name === "temperature_setpoint" && m.value === 23.5));
    while (!reported() && Date.now() - started < 3000) await new Promise((resolve) => setTimeout(resolve, 50));
    assert.ok(reported(), "the written value was not reported within three seconds");
  });

  test("a value outside the map's limits never reaches the server", async () => {
    const result = await sources.command(ADAPTER, id(), BOX, "temperature_setpoint", 28.5);
    assert.deepEqual(result, { outcome: "refused", reason: "out_of_range", status: null });
    assert.equal(await setpoint(), 23.5);
  });

  test("a reading the map does not mark as a command is not written", async () => {
    const result = await sources.command(ADAPTER, id(), BOX, "damper_position", 50);
    assert.equal(result.reason, "not_allowed");
  });

  test("the server's own refusal comes back with its status", async () => {
    // A map whose limits are wider than the server's: the platform refuses to save one,
    // so only a modified deployment could carry it, and the server still refuses.
    const wide = fixture();
    wide.readings.find((r) => r.key === "temperature_setpoint").command.limits = [0, 100];
    await stop();
    await register(operator(), wide);
    const result = await sources.command(ADAPTER, id(), BOX, "temperature_setpoint", 60);
    assert.equal(result.outcome, "refused");
    assert.equal(result.reason, "out_of_range");
    assert.equal(result.status.name, "BadOutOfRange");
    conforms(result);
    assert.equal(await setpoint(), 23.5);
  });

  test("a point that cannot be confirmed is not written", async () => {
    const moved = fixture();
    moved.readings.find((r) => r.key === "temperature_setpoint").address.relative_path[0].name = "no_such_point";
    await stop();
    await register(operator(), moved);
    const result = await sources.command(ADAPTER, id(), BOX, "temperature_setpoint", 22);
    assert.deepEqual(result, { outcome: "refused", reason: "not_found", status: null });
    assert.equal(await setpoint(), 23.5);
  });

  test("without a write sign-in, or with one the server does not let write, nothing is written", async () => {
    await stop();
    await register(body());
    assert.equal((await sources.command(ADAPTER, id(), BOX, "temperature_setpoint", 22)).reason, "not_allowed");
    await stop();
    await register(body({ identity: "username" }, { write_username: sim.operator.username, write_password: "placeholder-not-the-password" }));
    assert.equal((await sources.command(ADAPTER, id(), BOX, "temperature_setpoint", 22)).reason, "not_allowed");
    assert.equal(await setpoint(), 23.5);
  });

  test("a deployment that changes the write rate changes it for the session already open", async () => {
    const at = (rate) => ({ ...operator(), write: { identity: "username", rate } });
    await stop();
    await register(at({ per_second: 0.001, burst: 1 }));
    const write = () => sources.command(ADAPTER, id(), BOX, "temperature_setpoint", 23.5);
    assert.deepEqual([(await write()).outcome, (await write()).reason], ["accepted", "rate_limited"]);
    // A redeploy replaces the data source without closing the connection.
    await register(at({ per_second: 1000, burst: 5 }));
    await new Promise((resolve) => setTimeout(resolve, 20));
    assert.deepEqual([(await write()).outcome, (await write()).outcome], ["accepted", "accepted"]);
  });

  test("a connection that is down refuses at once and queues nothing", async () => {
    await stop();
    await register(operator());
    await sim.stop();
    const started = Date.now();
    let result;
    for (;;) {
      result = await sources.command(ADAPTER, id(), BOX, "temperature_setpoint", 22);
      if (result.reason === "no_connection" || Date.now() - started > 30_000) break;
      await new Promise((resolve) => setTimeout(resolve, 250));
    }
    assert.deepEqual(result, { outcome: "refused", reason: "no_connection", status: null });
  });
});
