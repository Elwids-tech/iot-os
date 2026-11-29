const protobuf = require("protobufjs");
const schema = `syntax = "proto2"; message Payload {
 optional uint64 timestamp=1; repeated Metric metrics=2; optional uint64 seq=3; optional string uuid=4; optional bytes body=5;
 message PropertyValue { optional uint32 type=1; optional bool is_null=2; optional uint32 int_value=3; optional uint64 long_value=4; optional float float_value=5; optional double double_value=6; optional bool boolean_value=7; optional string string_value=8; }
 message PropertySet { repeated string keys=1; repeated PropertyValue values=2; }
 message Metric { optional string name=1; optional uint64 alias=2; optional uint64 timestamp=3; optional uint32 datatype=4; optional bool is_historical=5; optional bool is_transient=6; optional bool is_null=7; optional PropertySet properties=9; optional uint32 int_value=10; optional uint64 long_value=11; optional float float_value=12; optional double double_value=13; optional bool boolean_value=14; optional string string_value=15; optional bytes bytes_value=16; }
}`;
const Payload = protobuf.parse(schema).root.lookupType("Payload");
const types = { Int64: 4, Double: 10, Boolean: 11, String: 12 };
// Adapter metrics carry their provenance and, for results without a decoder
// observedAt, `timestamp_source: receipt` so the runtime does not treat the receipt
// time as the device's (spec 020, FR-050), or `server` for a value a server confirmed
// at that time (spec 038).
function metric(name, datatype, value, timestamp, provenance, options = {}) {
  const result = { name, datatype: types[datatype], timestamp };
  if (value == null || options.quality === "bad") result.isNull = true;
  else
    result[
      {
        Int64: "longValue",
        Double: "doubleValue",
        Boolean: "booleanValue",
        String: "stringValue",
      }[datatype]
    ] = value;
  if (options.historical) result.isHistorical = true;
  const keys = [];
  const values = [];
  if (provenance) {
    keys.push("installation_uuid", "adapter_revision_uuid");
    values.push(
      { type: 12, stringValue: provenance.installation_uuid },
      { type: 12, stringValue: provenance.adapter_revision_uuid },
    );
  }
  if (options.receipt || options.server) {
    keys.push("timestamp_source");
    values.push({ type: 12, stringValue: options.receipt ? "receipt" : "server" });
  }
  // A connector source's quality (spec 038, research R4): absent for good; a bad value
  // is sent as null with its reason.
  if (options.quality === "uncertain" || options.quality === "bad") {
    keys.push("quality");
    values.push({ type: 12, stringValue: options.quality });
    if (options.reason) {
      keys.push("quality_reason");
      values.push({ type: 12, stringValue: [...String(options.reason)].slice(0, 120).join("") });
    }
  }
  if (keys.length) result.properties = { keys, values };
  return result;
}
// `extra`: the payload's own uuid and body, which name and carry something that is not a
// metric (a command's result, spec 040).
function encode(seq, metrics = [], timestamp = Date.now(), extra = {}) {
  return Buffer.from(
    Payload.encode(Payload.create({ timestamp, seq, metrics, ...extra })).finish(),
  );
}
// A decoded metric's value as JavaScript carries it: a command's value (spec 040).
// Signed integers travel as their unsigned bits.
function value(m) {
  if (!m || m.isNull) return null;
  const long = (v) => (typeof v === "object" && v !== null ? v : protobuf.util.Long ? protobuf.util.Long.fromValue(v) : v);
  switch (m.datatype) {
    case 11:
      return Boolean(m.booleanValue);
    case 9:
      return m.floatValue ?? null;
    case 10:
      return m.doubleValue ?? null;
    case 12:
    case 14:
    case 15:
      return m.stringValue ?? null;
    case 1:
      return ((m.intValue ?? 0) << 24) >> 24;
    case 2:
      return ((m.intValue ?? 0) << 16) >> 16;
    case 3:
      return (m.intValue ?? 0) | 0;
    case 5:
    case 6:
    case 7:
      return (m.intValue ?? 0) >>> 0;
    case 4: {
      const v = long(m.longValue ?? 0);
      return typeof v === "object" ? v.toSigned().toNumber() : Number(BigInt.asIntN(64, BigInt(v)));
    }
    case 8: {
      const v = long(m.longValue ?? 0);
      return typeof v === "object" ? v.toUnsigned().toNumber() : Number(v);
    }
    default:
      return null;
  }
}
module.exports = { Payload, metric, encode, value };
