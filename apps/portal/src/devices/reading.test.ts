import { describe, expect, it } from "vitest"
import type { Device, DeviceReading } from "@iot-os/api-client"
import { rowReading } from "./reading"

const at = "2027-01-01T10:00:00Z"
const device = (extra: Partial<Device> = {}) =>
  ({ uuid: "d1", lifecycle: "active", presence: "online", deployment_status: "applied", last_seen_at: at, offline_alert: null, ...extra }) as Device
const reading = (extra: Partial<NonNullable<DeviceReading["reading"]>> = {}, alert: DeviceReading["alert"] = null): DeviceReading => ({
  device_uuid: "d1",
  reading: {
    parameter_uuid: "p1", key: "temperature", label: "Temperature", unit: "°C", data_type: "number", precision: 1,
    value: 8.44, quality: "good", uncertain: false, source_bad: false, observed_at: at, received_at: at, ...extra,
  },
  alert,
})
const known = (answer?: DeviceReading, state: "asking" | "unavailable" | "known" = "known") => ({ state, of: new Map(answer ? [["d1", answer]] : []) })

describe("rowReading", () => {
  it("says a good value with the profile's decimals and the alert that watches it", () => {
    expect(rowReading(device(), known(reading()))).toMatchObject({ kind: "value", value: "8.4", unit: "°C", severity: null, stale: false, uncertain: false, at })
    expect(rowReading(device(), known(reading({}, { uuid: "a1", severity: "warning" })))).toMatchObject({ severity: "warning" })
    expect(rowReading(device(), known(reading({ value: false, unit: null })))).toMatchObject({ value: "Off" })
    expect(rowReading(device(), known(reading({ value: "Defrost", unit: null })))).toMatchObject({ value: "Defrost" })
  })
  it("puts not set up before everything", () => {
    const asked = known(reading(), "unavailable")
    expect(rowReading(device({ lifecycle: "registered", presence: "offline" }), asked)).toMatchObject({ kind: "words", words: "Not set up" })
    expect(rowReading(device({ lifecycle: "registered", deployment_status: "failed" }), asked)).toMatchObject({ words: "Configuration failed", tone: "critical" })
  })
  it("says offline, with no value, whatever the readings", () => {
    const alert = { uuid: "a1", kind: "device_offline", cause: null, since: "2027-01-01T09:00:00Z", subject: null } as Device["offline_alert"]
    for (const state of ["asking", "unavailable", "known"] as const) {
      expect(rowReading(device({ presence: "offline" }), known(reading(), state))).toEqual({ kind: "words", words: "Offline", tone: "critical", at })
      expect(rowReading(device({ offline_alert: alert }), known(reading(), state))).toMatchObject({ words: "Offline", at: alert!.since })
    }
    // The runtime reports a deactivated device offline; what it last said stays, muted.
    expect(rowReading(device({ lifecycle: "deactivated", presence: "offline" }), known(reading({ quality: "inactive" })))).toMatchObject({ kind: "value", stale: true })
  })
  it("marks stale and uncertain values, and says when there is no valid one", () => {
    expect(rowReading(device(), known(reading({ quality: "stale", uncertain: true })))).toMatchObject({ stale: true, uncertain: true })
    expect(rowReading(device(), known(reading({ quality: "uncertain" })))).toMatchObject({ stale: false, uncertain: true })
    for (const bad of [{ source_bad: true }, { quality: "invalid" as const }, { value: null }])
      expect(rowReading(device(), known(reading(bad)))).toEqual({ kind: "words", words: "No valid reading", tone: "muted", at })
  })
  it("tells never reported from not known", () => {
    expect(rowReading(device(), known({ device_uuid: "d1", reading: null, alert: null }))).toMatchObject({ words: "No readings yet" })
    expect(rowReading(device(), known(undefined, "unavailable"))).toEqual({ kind: "none" })
    expect(rowReading(device(), known(undefined, "asking"))).toEqual({ kind: "asking" })
    // A new page is asked for while the first one's readings show.
    expect(rowReading(device(), known(reading(), "asking"))).toMatchObject({ kind: "value" })
  })
})
