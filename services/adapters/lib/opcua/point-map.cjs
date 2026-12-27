// The point map rules no schema states (contracts/pointmaps/v1/point-map.v1.rules.json,
// the same cases as tooling/verify-devices-contracts.py): unique reading keys and source
// ids, overrides and missing that name readings of the map, and one way of addressing.
//
// A command point (spec 040, ADR-056) has rules of its own, against the map and against
// what the server says about the point (opcua-read.v1: writable, range, states) when
// that is known.
function commandProblems(reading, index, keys, point) {
  const command = reading.command;
  if (!command) return [];
  const at = `/readings/${index}/command`;
  const found = [];
  if ((reading.scale ?? 1) !== 1 || (reading.offset ?? 0) !== 0) found.push({ rule: "scaled_command", at });
  const { limits, states } = command;
  if (limits && limits[0] >= limits[1]) found.push({ rule: "limits_reversed", at: `${at}/limits` });
  if ("state_key" in command && !keys.has(command.state_key)) found.push({ rule: "unknown_state_reading", at: `${at}/state_key` });
  if (command.override) {
    const automatic = command.override.automatic;
    const allowed = reading.data_type === "boolean" ? typeof automatic === "boolean"
      : reading.data_type === "state" ? typeof automatic === "number" && (states || []).includes(automatic)
        : typeof automatic === "number" && Boolean(limits) && limits[0] <= automatic && automatic <= limits[1];
    if (!allowed) found.push({ rule: "automatic_outside_limits", at: `${at}/override/automatic` });
  }
  if (!point) return found;
  if (!point.writable) return [...found, { rule: "not_writable", at }];
  if (limits && point.range && (limits[0] < point.range[0] || limits[1] > point.range[1])) found.push({ rule: "limits_wider", at: `${at}/limits` });
  if (states && point.states && states.some((state) => (point.states[state] ?? null) === null)) found.push({ rule: "states_unknown", at: `${at}/states` });
  return found;
}

// `server`: what the server says about a point of each reading, by reading key, when known.
function problems(map, server = null) {
  const found = [];
  const keys = new Set();
  map.readings.forEach((reading, index) => {
    if (keys.has(reading.key)) found.push({ rule: "duplicate_reading_key", at: `/readings/${index}/key` });
    keys.add(reading.key);
  });
  const patterned = map.readings.map((r) => r.address.relative_path.some((segment) => "pattern" in segment));
  if (patterned.some(Boolean) && !patterned.every(Boolean)) {
    const index = patterned.findIndex((p) => p !== patterned[0]);
    found.push({ rule: "mixed_addressing", at: `/readings/${index}/address/relative_path` });
  }
  map.readings.forEach((reading, index) => found.push(...commandProblems(reading, index, keys, server?.[reading.key] ?? null)));
  const sources = new Set();
  map.equipment.forEach((equipment, index) => {
    if (sources.has(equipment.source_id)) found.push({ rule: "duplicate_source_id", at: `/equipment/${index}/source_id` });
    sources.add(equipment.source_id);
    const missing = equipment.missing || [];
    for (const key of Object.keys(equipment.overrides || {})) {
      if (!keys.has(key)) found.push({ rule: "unknown_reading", at: `/equipment/${index}/overrides/${key}` });
      else if (missing.includes(key)) found.push({ rule: "overridden_and_missing", at: `/equipment/${index}/overrides/${key}` });
    }
    missing.forEach((key, position) => {
      if (!keys.has(key)) found.push({ rule: "unknown_reading", at: `/equipment/${index}/missing/${position}` });
    });
  });
  return found;
}

// Readings × equipment, less what is missing: the point count checked against the limit.
function pointCount(map) {
  return map.equipment.reduce((total, e) => total + map.readings.length - (e.missing || []).length, 0);
}

module.exports = { commandProblems, pointCount, problems };
