import { describe, expect, it } from "vitest"
import { ApiError, type DeviceDefinition, type DeviceProfileParameter } from "@iot-os/api-client"
import {
  autoMatches,
  configurationChanges,
  conversionShort,
  draftProblems,
  mappingGroup,
  metricFits,
  sameConfiguration,
  sourceProblems,
} from "./mapping"

const parameter = (
  key: string,
  label: string,
  data_type: DeviceProfileParameter["data_type"] = "number",
  ingress_conversion: DeviceProfileParameter["ingress_conversion"] = null,
) => ({ uuid: "p-" + key, key, label, data_type, ingress_conversion })
const metric = (name: string, datatype: string) => ({ name, datatype, value: 1 })

describe("metricFits", () => {
  it("accepts the datatypes the API accepts", () => {
    expect(metricFits(parameter("t", "T"), "Int16")).toBe(true)
    expect(metricFits(parameter("t", "T", "integer"), "Double")).toBe(false)
    expect(metricFits(parameter("on", "On", "boolean"), "String")).toBe(false)
  })
  it("lets a converted float feed an integer", () => {
    const counts = parameter("c", "Count", "integer", { source_unit: null, multiplier: 10, offset: 0 })
    expect(metricFits(counts, "Float")).toBe(true)
  })
})

describe("autoMatches", () => {
  it("matches names loosely and skips incompatible types", () => {
    const parameters = [
      parameter("pm2_5", "PM2.5"),
      parameter("co2", "CO2", "integer"),
      parameter("humidity", "Humidity"),
    ]
    expect(
      autoMatches(parameters, [
        metric("pm 2.5", "Float"),
        metric("CO2", "Double"),
        metric("Humidity", "Float"),
      ]),
    ).toEqual([
      { parameter_uuid: "p-pm2_5", metric: "pm 2.5", command_metric: null },
      { parameter_uuid: "p-humidity", metric: "Humidity", command_metric: null },
    ])
  })
})

describe("autoMatches with commands", () => {
  it("sends a commandable parameter's command to its matched metric", () => {
    expect(
      autoMatches(
        [{ ...parameter("power", "Power", "boolean"), accepts_command: true }, parameter("rssi", "RSSI", "integer")],
        [metric("power", "Boolean"), metric("rssi", "Int32")],
      ),
    ).toEqual([
      { parameter_uuid: "p-power", metric: "power", command_metric: "power" },
      { parameter_uuid: "p-rssi", metric: "rssi", command_metric: null },
    ])
  })
})

describe("draftProblems", () => {
  const mappings = [
    { parameter_uuid: "p-a", metric: "A", command_metric: null },
    { parameter_uuid: "p-b", metric: "B", command_metric: "B" },
  ]
  it("puts mapping errors on their rows and keeps the rest general", () => {
    const error = new ApiError(422, {
      message: "Invalid",
      errors: {
        "mappings.0": ["The source datatype is incompatible with this profile parameter."],
        "mappings.1.command_metric": ["Commands require a writable profile parameter."],
        "mappings.1.ingress_conversion": ["The multiplier must not be zero."],
        "mappings.p-c": ["Map C before activation."],
        runtime: ["The runtime rejected this configuration."],
      },
    })
    expect(draftProblems(error, mappings)).toEqual({
      rows: {
        "p-a": { metric: "The source datatype is incompatible with this profile parameter." },
        "p-b": {
          command: "Commands require a writable profile parameter.",
          conversion: "The multiplier must not be zero.",
        },
        "p-c": { metric: "Map C before activation." },
      },
      general: ["The runtime rejected this configuration."],
    })
  })
  it("falls back to the message and ignores other failures", () => {
    expect(draftProblems(new ApiError(422, { message: "Select a discovered source." }), [])).toEqual({
      rows: {},
      general: ["Select a discovered source."],
    })
    expect(draftProblems(new ApiError(409, {}), mappings)).toBeNull()
  })
})

describe("sameConfiguration", () => {
  const definition = {
    profile_artifact_uuid: "artifact",
    birth_revision: 2,
    source: { candidate_uuid: "source" },
    mappings: [
      { parameter_uuid: "p-b", metric: "B", command_metric: null, conversion_mode: "profile", ingress_conversion: { source_unit: "°F", multiplier: 2, offset: 0 } },
      { parameter_uuid: "p-a", metric: "A", command_metric: null, conversion_mode: "custom", ingress_conversion: { source_unit: null, multiplier: 10, offset: 1 } },
    ],
  } as unknown as DeviceDefinition
  const draft = {
    artifact_uuid: "artifact",
    candidate_uuid: "source",
    birth_revision: 2,
    mappings: [
      { parameter_uuid: "p-a", metric: "A", command_metric: null, conversion_mode: "custom" as const, ingress_conversion: { offset: 1, multiplier: 10, source_unit: null } },
      { parameter_uuid: "p-b", metric: "B", command_metric: null },
    ],
  }
  it("ignores order and the resolved profile conversion", () => {
    expect(sameConfiguration(draft, definition)).toBe(true)
  })
  it("notices a changed source metric or birth", () => {
    expect(sameConfiguration({ ...draft, birth_revision: 3 }, definition)).toBe(false)
    expect(
      sameConfiguration({ ...draft, mappings: [draft.mappings[0], { ...draft.mappings[1], metric: "C" }] }, definition),
    ).toBe(false)
    expect(sameConfiguration(draft, undefined)).toBe(false)
  })
})

describe("sourceProblems", () => {
  const reported = (key: string, label: string, data_type: DeviceProfileParameter["data_type"] = "number") => ({
    ...parameter(key, label, data_type),
    reports_state: true,
    kind: "measurement" as const,
  })
  it("names the missing and mistyped metrics as the server does", () => {
    const parameters = [reported("flow_rate", "Flow rate"), reported("total_volume", "Total volume"), reported("level", "Level")]
    expect(sourceProblems(parameters, [metric("Flow Rate", "Double"), metric("level", "String")])).toEqual([
      "missing metric total_volume",
      "datatype String for number parameter level",
    ])
    expect(sourceProblems(parameters, [metric("flow_rate", "Double"), metric("totalVolume", "Int32"), metric("Level", "Float")])).toEqual([])
  })
  it("ignores parameters that are not reported or are derived", () => {
    const derived = { ...reported("energy", "Energy"), kind: "derived" as const }
    const silent = { ...reported("setpoint", "Setpoint"), reports_state: false }
    expect(sourceProblems([derived, silent], [])).toEqual([])
  })
})

describe("mappingGroup", () => {
  const p = parameter("t", "T")
  const scaled = parameter("t", "T", "number", { source_unit: "°F", multiplier: 0.5556, offset: -17.78 })
  const mapping = { parameter_uuid: "p-t", metric: "T", command_metric: null }
  const base = { parameter: p, mapping, match: mapping, metrics: [metric("T", "Double")], required: true }

  it("puts a row that keeps the configuration from working first", () => {
    expect(mappingGroup({ ...base, mapping: undefined })).toBe("attention")
    expect(mappingGroup({ ...base, metrics: [metric("U", "Double")] })).toBe("attention")
    expect(mappingGroup({ ...base, problem: true })).toBe("attention")
    // What the source sends is not known yet, so nothing is missing yet.
    expect(mappingGroup({ ...base, metrics: undefined })).toBe("matched")
  })
  it("lets a reading its source never sent stay unconnected", () => {
    expect(mappingGroup({ ...base, mapping: undefined, required: false })).toBe("absent")
  })
  it("tells a match by name from what this device sets itself", () => {
    expect(mappingGroup(base)).toBe("matched")
    expect(mappingGroup({ ...base, mapping: { ...mapping, command_metric: "T" } })).toBe("matched")
    expect(mappingGroup({ ...base, match: undefined })).toBe("own")
    expect(mappingGroup({ ...base, mapping: { ...mapping, command_metric: "SetT" } })).toBe("own")
    expect(mappingGroup({ ...base, mapping: { ...mapping, conversion_mode: "custom" } })).toBe("own")
  })
  it("does not count an adapter's conversion turned off unless the profile has one", () => {
    const off = { ...mapping, conversion_mode: "none" as const }
    expect(mappingGroup({ ...base, mapping: off })).toBe("matched")
    expect(mappingGroup({ ...base, parameter: scaled, mapping: off })).toBe("own")
  })
})

describe("conversionShort", () => {
  it("says only what the conversion does", () => {
    expect(conversionShort({ source_unit: "°F", multiplier: 0.555556, offset: -17.7778 })).toBe("from °F × 0.5556 − 17.78")
    expect(conversionShort({ source_unit: null, multiplier: 0.1, offset: 0 })).toBe("× 0.1")
    expect(conversionShort({ source_unit: null, multiplier: 1, offset: 2 })).toBe("+ 2")
    expect(conversionShort(null)).toBeNull()
  })
})

describe("configurationChanges", () => {
  const parameters = [parameter("t", "Temperature"), parameter("h", "Humidity"), parameter("fan", "Fan speed")]
  const side = (revision: number, mappings: Parameters<typeof configurationChanges>[0]["mappings"]) => ({
    artifact_uuid: "a" + revision,
    candidate_uuid: "c",
    birth_revision: 1,
    profile: { uuid: "profile", name: "Air", revision },
    parameters,
    mappings,
  })
  const t = { parameter_uuid: "p-t", metric: "T", command_metric: null }
  const fan = { parameter_uuid: "p-fan", metric: "fan", command_metric: "fan" }

  it("says nothing when nothing differs, also when a list is in another order", () => {
    expect(configurationChanges(side(1, [t, fan]), side(1, [fan, t]))).toEqual([])
  })
  it("names readings that came, went and moved, and a new profile revision", () => {
    expect(
      configurationChanges(side(1, [t, fan]), side(2, [{ ...t, metric: "T2" }, { ...t, parameter_uuid: "p-h", metric: "H" }])),
    ).toEqual([
      "Profile revision 2 instead of 1",
      "Connected: Humidity",
      "No longer connected: Fan speed",
      "Temperature: comes from T2 instead of T",
    ])
  })
  it("names conversions and commands, but not a target that only follows its reading", () => {
    const custom = {
      ...t,
      conversion_mode: "custom" as const,
      ingress_conversion: { source_unit: "°F", multiplier: 0.5556, offset: -17.78 },
    }
    expect(configurationChanges(side(1, [t]), side(1, [custom]))).toEqual(["Temperature: converted from °F × 0.5556 − 17.78"])
    expect(configurationChanges(side(1, [custom]), side(1, [t]))).toEqual(["Temperature: saved as sent"])
    expect(configurationChanges(side(1, [fan]), side(1, [{ ...fan, command_metric: null }]))).toEqual(["Fan speed: commands off"])
    expect(configurationChanges(side(1, [fan]), side(1, [{ ...fan, command_metric: "set" }]))).toEqual(["Fan speed: commands go to set"])
    expect(configurationChanges(side(1, [fan]), side(1, [{ ...fan, metric: "f2", command_metric: "f2" }]))).toEqual([
      "Fan speed: comes from f2 instead of fan",
    ])
  })
})
