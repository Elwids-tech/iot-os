import { describe, expect, it } from "vitest"
import type { DeviceProfileParameter, ThresholdDefinition } from "@iot-os/api-client"
import { addedRange, definitionOf, levelOf, rowsError, rowsOf, stateOptions, summaryOf, thresholdKind, withLevel } from "./model"

const parameter = (extra: Partial<DeviceProfileParameter>) => ({ data_type: "number", kind: "measurement", display: null, validation: null, ...extra }) as DeviceProfileParameter

describe("thresholdKind", () => {
  it("follows the reading", () => {
    expect(thresholdKind(parameter({}))).toBe("numeric")
    expect(thresholdKind(parameter({ kind: "counter" }))).toBe("counter")
    expect(thresholdKind(parameter({ data_type: "boolean" }))).toBe("values")
    expect(thresholdKind(parameter({ data_type: "string" }))).toBeNull()
  })
})

describe("stateOptions", () => {
  it("names a switch's two states from the profile", () => {
    const door = parameter({ data_type: "boolean", display: { states: [{ value: true, label: "Open" }, { value: false, label: "Closed" }] } })

    expect(stateOptions(door)).toEqual([{ value: "true", label: "Open" }, { value: "false", label: "Closed" }])
  })

  it("lists the choices the profile allows", () => {
    const mode = parameter({ data_type: "enum", validation: { rule: { in: [{ var: "value" }, ["auto", "off"]] } } })

    expect(stateOptions(mode).map((option) => option.value)).toEqual(["auto", "off"])
  })
})

describe("rows", () => {
  const stored: ThresholdDefinition = {
    ranges: [
      { key: "r2", from: 8, label: "Too warm", level: "critical", alert: true },
      { key: "r1", from: null, label: "Normal", level: "normal", alert: false },
    ],
    hold_seconds: 60,
    margin: 0.5,
  }

  it("starts a reading with only a normal range", () => {
    expect(rowsOf("numeric", undefined)).toMatchObject([{ from: "", label: "Normal", level: "normal", alert: false }])
  })

  it("shows the lowest range first and keeps what the editor does not offer", () => {
    const rows = rowsOf("numeric", stored)

    expect(rows.map((row) => row.from)).toEqual(["", "8"])
    expect(definitionOf("numeric", rows, stored)).toEqual({ ranges: [stored.ranges![1], stored.ranges![0]], hold_seconds: 60, margin: 0.5 })
  })

  it("saves ranges in order, however they were added, and alerts on nothing new", () => {
    const rows = rowsOf("numeric", undefined)
    rows.push({ ...addedRange("warning"), from: "8" })
    rows.push({ ...addedRange("warning"), from: "5", label: "Warm" })

    expect(definitionOf("numeric", rows).ranges).toEqual([
      { from: null, label: "Normal", level: "normal", alert: false },
      { from: 5, label: "Warm", level: "warning", alert: false },
      { from: 8, label: "Warning", level: "warning", alert: false },
    ])
  })

  it("fills a new range from its preset", () => {
    expect(addedRange("critical")).toMatchObject({ from: "", label: "Critical", level: "critical", alert: false })
  })

  it("renames a preset with its level and keeps a name of the user's own", () => {
    const preset = addedRange("warning")

    expect(withLevel(preset, "critical")).toMatchObject({ label: "Critical", level: "critical" })
    expect(withLevel({ ...preset, label: "Warm", color: "#2e90fa" }, "critical")).toMatchObject({ label: "Warm", level: "critical", color: "#2e90fa" })
  })

  it("keeps a row's own colour, and saves none where it has its level's", () => {
    const rows = rowsOf("numeric", { ranges: [{ key: "r1", from: null, label: "Fine", level: "normal", color: "#2e90fa", alert: false }] })
    rows.push({ ...addedRange("warning"), from: "5" })

    expect(definitionOf("numeric", rows).ranges!.map((range) => range.color)).toEqual(["#2e90fa", undefined])
    expect("color" in definitionOf("numeric", rows).ranges![1]).toBe(false)
  })

  it("stops a row alerting once it is normal", () => {
    const rows = rowsOf("numeric", stored)
    rows[1].level = "normal"

    expect(definitionOf("numeric", rows, stored).ranges![1].alert).toBe(false)
  })

  it("says what is missing before the server is asked", () => {
    const rows = rowsOf("numeric", undefined)
    rows.push(addedRange("warning"))

    expect(rowsError("numeric", rows)).toBe("Enter where each range starts.")
    rows[1].from = "5"
    rows.push({ ...addedRange("critical"), from: "5.0" })
    expect(rowsError("numeric", rows)).toBe("Two ranges start at the same value.")
    rows[2].from = "8"
    expect(rowsError("numeric", rows)).toBeNull()
  })

  it("keeps a level for each state", () => {
    const rows = rowsOf("values", undefined, [{ value: "true", label: "Open" }, { value: "false", label: "Closed" }])
    rows[0].level = "critical"

    expect(definitionOf("values", rows)).toEqual({
      values: [
        { value: "true", label: "Open", level: "critical", alert: false },
        { value: "false", label: "Closed", level: "normal", alert: false },
      ],
    })
  })
})

describe("what applies to a reading", () => {
  const definition: ThresholdDefinition = {
    ranges: [
      { from: null, label: "Cold", level: "warning", alert: false },
      { from: 0, label: "Normal", level: "normal", alert: false },
      { from: 5, label: "Warm", level: "warning", alert: false },
    ],
  }

  it("puts a value in its range, the start belonging to it", () => {
    expect([-1, 0, 5].map((value) => levelOf(definition, value)?.label)).toEqual(["Cold", "Normal", "Warm"])
    expect(levelOf(definition, "5")).toBeNull()
  })

  it("reads the ranges that are not normal in a line", () => {
    expect(summaryOf(definition, "°C")).toBe("Cold below 0 · Warm from 5 °C")
    expect(summaryOf({ values: [{ value: "true", label: "Open", level: "critical", alert: false }] }, null)).toBe("Open is critical")
  })
})
