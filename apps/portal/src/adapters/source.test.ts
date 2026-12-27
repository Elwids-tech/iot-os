import { describe, expect, it } from "vitest"
import type { DeviceAdapter } from "@iot-os/api-client"
import { said } from "./source"

const draft = (changes: Partial<DeviceAdapter> = {}) =>
  said({ name: "Meter", artifact_uuid: "a1", code: "function decode() {}", fixtures: [], source: { type: "platform", topics: ["meters/1"] }, ...changes })
const webhook = (auth: object) => ({ type: "webhook", auth }) as DeviceAdapter["source"]

describe("what an adapter's draft says", () => {
  it("is the same once the API stored it", () => {
    const sample = { name: "One", payload: { b: 1, a: " x ", note: "", extra: {} } }
    const read = { payload: { a: "x", b: 1, note: null, extra: [] }, name: "One" }
    expect(draft({ name: " Meter ", code: "function decode() {}\n", fixtures: [sample] as never })).toBe(draft({ fixtures: [read] as never }))
    expect(draft({ source: webhook({ mode: "header", header: "X-Token", scheme: "" }) })).toBe(draft({ source: webhook({ mode: "header", header: "X-Token", scheme: null }) }))
  })

  it("differs with every part someone can change", () => {
    const others = [
      draft({ name: "Other" }),
      draft({ artifact_uuid: "a2" }),
      draft({ code: "function decode() { return [] }" }),
      draft({ fixtures: [{ name: "One", payload: 0 }] as never }),
      draft({ source: { type: "platform", topics: ["meters/2"] } }),
      draft({ source: webhook({ mode: "header", header: "X-Token", scheme: null }) }),
      draft({ source: webhook({ mode: "header", header: "X-Other", scheme: null }) }),
    ]
    expect(new Set([draft(), ...others]).size).toBe(others.length + 1)
  })
})
