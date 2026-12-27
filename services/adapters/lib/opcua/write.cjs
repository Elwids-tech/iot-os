// Writing one command to a building's server (spec 040, ADR-056, contracts/adapters/v1
// command-result.v1).
//
// A command names a device of a deployed point map, one of its readings and a value. It
// is written only when the map marks the reading as a command, the value is inside the
// map's limits, the node is confirmed as the point the map names (the same path-of-names
// resolution collecting uses) and the server lets the write sign-in write it. The session
// is the connection's own write session, signed in as the write identity: opened on first
// use and closed when idle, so a connection that only reads never holds one.
//
// Nothing here waits or retries: a command over the connection's rate limit, or for a
// server that cannot be reached, is refused at once, and a command id answered before is
// answered again from the record instead of being written twice.
const { AttributeIds, DataType, DataValue, Variant, VariantArrayType } = require("node-opcua-client");
const { resolveMap } = require("./resolve.cjs");
const { ConnectionFailed, open } = require("./session.cjs");

const IDLE_MS = 60_000;
const OPEN_TIMEOUT_MS = 8_000;
const REMEMBER_MS = 10 * 60_000;
const REMEMBER_MOST = 2_000;
const RATE = { perSecond: 10, burst: 20 };

const refused = (reason, status = null) => ({ outcome: "refused", reason, status });
const statusOf = (code) => ({ code: code.value >>> 0, name: String(code.name).slice(0, 64) });

/** Why the server's bad status failed the command. */
function reasonOf(name) {
  if (/BadUserAccessDenied|BadIdentityToken|BadSecurityModeInsufficient/.test(name)) return "not_allowed";
  if (/BadOutOfRange/.test(name)) return "out_of_range";
  if (/BadTypeMismatch/.test(name)) return "wrong_type";
  if (/BadNotWritable|BadWriteNotSupported/.test(name)) return "not_writable";
  if (/BadNodeIdUnknown|BadNodeIdInvalid|BadAttributeIdInvalid/.test(name)) return "not_found";
  if (/BadSession|BadSecureChannel|BadConnection|BadNotConnected|BadServerNotConnected|BadCommunicationError|BadTimeout|BadServerHalted/.test(name)) return "no_connection";
  return "refused";
}

/** A token bucket: `burst` writes at once, refilled at `perSecond`. Never waits. */
class Bucket {
  constructor({ perSecond = RATE.perSecond, burst = RATE.burst } = {}, now = Date.now) {
    this.perSecond = perSecond;
    this.burst = burst;
    this.now = now;
    this.tokens = burst;
    this.at = now();
  }

  take() {
    const now = this.now();
    this.tokens = Math.min(this.burst, this.tokens + ((now - this.at) / 1000) * this.perSecond);
    this.at = now;
    if (this.tokens < 1) return false;
    this.tokens -= 1;
    return true;
  }
}

/**
 * What the map lets be sent to a reading: null when the value may be sent, otherwise the
 * refusal. The platform checked this before the command left it; it is checked again
 * here because this is the last place before the building.
 */
function mapRefusal(reading, value) {
  const command = reading?.command;
  if (!command) return refused("not_allowed");
  if ((reading.scale ?? 1) !== 1 || (reading.offset ?? 0) !== 0) return refused("not_allowed");
  if (reading.data_type === "boolean") return typeof value === "boolean" ? null : refused("wrong_type");
  if (typeof value !== "number" || !Number.isFinite(value)) return refused("wrong_type");
  if (reading.data_type === "state") {
    if (!Number.isInteger(value)) return refused("wrong_type");
    return (command.states || []).includes(value) ? null : refused("out_of_range");
  }
  if (reading.data_type !== "number" || !command.limits) return refused("not_allowed");
  return value >= command.limits[0] && value <= command.limits[1] ? null : refused("out_of_range");
}

const INTEGERS = {
  [DataType.SByte]: [-128, 127],
  [DataType.Byte]: [0, 255],
  [DataType.Int16]: [-32768, 32767],
  [DataType.UInt16]: [0, 65535],
  [DataType.Int32]: [-2147483648, 2147483647],
  [DataType.UInt32]: [0, 4294967295],
};

/** The value as the node's built-in type carries it; undefined when it does not fit. */
function coerce(dataType, value) {
  if (dataType === DataType.Boolean) return typeof value === "boolean" ? value : undefined;
  if (typeof value !== "number" || !Number.isFinite(value)) return undefined;
  if (dataType === DataType.Float || dataType === DataType.Double) return value;
  const range = INTEGERS[dataType];
  if (range) return Number.isInteger(value) && value >= range[0] && value <= range[1] ? value : undefined;
  if (dataType === DataType.Int64 || dataType === DataType.UInt64) {
    if (!Number.isSafeInteger(value) || (dataType === DataType.UInt64 && value < 0)) return undefined;
    const big = BigInt.asUintN(64, BigInt(value));
    return [Number(big >> 32n), Number(big & 0xffffffffn)];
  }
  return undefined;
}

/**
 * Writes one value through an open session. connection: from session.open(); map: the
 * deployed point map; sourceId: the equipment's source id; key: the reading's key.
 * Resolves to { outcome: "accepted" | "refused", reason?, status }.
 */
async function writePoint(connection, map, sourceId, key, value) {
  const reading = map.readings.find((r) => r.key === key);
  const equipment = map.equipment.find((e) => e.source_id === sourceId);
  const early = mapRefusal(reading, value);
  if (early) return early;
  if (!equipment || (equipment.missing || []).includes(key)) return refused("not_found");
  // Only this equipment and this reading: one translate call, and nothing cached, so a
  // node that moved since the map was deployed is never written by its old id.
  const override = equipment.overrides?.[key];
  const [entry] = await resolveMap(connection, { ...map, readings: [reading], equipment: [{ ...equipment, missing: [], overrides: override ? { [key]: override } : {} }] });
  const node = entry?.points?.[key];
  if (!node) return refused("not_found");
  const [level] = await connection.session.read([{ nodeId: node, attributeId: AttributeIds.UserAccessLevel }]);
  if (!level.statusCode.isGood()) return refused(reasonOf(level.statusCode.name), statusOf(level.statusCode));
  if ((Number(level.value?.value) & 2) !== 2) return refused("not_writable");
  const dataType = await connection.session.getBuiltInDataType(node);
  const coerced = coerce(dataType, value);
  if (coerced === undefined) return refused("wrong_type");
  const code = await connection.session.write({
    nodeId: node,
    attributeId: AttributeIds.Value,
    value: new DataValue({ value: new Variant({ dataType, arrayType: VariantArrayType.Scalar, value: coerced }) }),
  });
  if (code.isGood()) return { outcome: "accepted", status: statusOf(code) };
  return refused(reasonOf(code.name), statusOf(code));
}

/**
 * One connection's writes: its write session, its rate limit and its record of the
 * commands it answered. settings: session settings signed in as the write identity, or
 * null when the deployment carries no write sign-in.
 */
class Writer {
  constructor(settings, { rate = RATE, bucket = null, idleMs = IDLE_MS, now = Date.now, connect = open } = {}) {
    this.settings = settings;
    this.bucket = bucket || new Bucket(rate, now);
    this.idleMs = idleMs;
    this.now = now;
    this.connect = connect;
    this.opening = null;
    this.timer = null;
    this.answered = new Map(); // command id -> { at, result: Promise }
  }

  /**
   * Answers a command once. A command id seen before gets the answer it got, so a
   * redelivery cannot write a second time.
   */
  command(id, map, sourceId, key, value) {
    const known = this.answered.get(id);
    if (known) return known.result;
    const result = this._write(map, sourceId, key, value).catch((error) => {
      this._drop();
      return refused(error instanceof ConnectionFailed && error.reason === "sign_in_refused" ? "not_allowed" : "no_connection");
    });
    this.answered.set(id, { at: this.now(), result });
    this._forget();
    return result;
  }

  async _write(map, sourceId, key, value) {
    if (!this.settings) return refused("not_allowed");
    const early = mapRefusal(map.readings.find((r) => r.key === key), value);
    if (early) return early;
    if (!this.bucket.take()) return refused("rate_limited");
    const connection = await this._session();
    const result = await writePoint(connection, map, sourceId, key, value);
    if (result.reason === "no_connection") this._drop();
    return result;
  }

  _session() {
    clearTimeout(this.timer);
    this.timer = setTimeout(() => this._drop(), this.idleMs);
    this.timer.unref?.();
    this.opening ??= this.connect({ ...this.settings, timeoutMs: OPEN_TIMEOUT_MS });
    return this.opening;
  }

  _drop() {
    clearTimeout(this.timer);
    const opening = this.opening;
    this.opening = null;
    opening?.then((connection) => connection.close()).catch(() => {});
  }

  _forget() {
    const before = this.now() - REMEMBER_MS;
    for (const [id, entry] of this.answered) {
      if (entry.at >= before && this.answered.size <= REMEMBER_MOST) break;
      this.answered.delete(id);
    }
  }

  async close() {
    this._drop();
  }
}

module.exports = { Bucket, RATE, Writer, coerce, mapRefusal, reasonOf, writePoint };
