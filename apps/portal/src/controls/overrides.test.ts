import { describe, expect, it } from "vitest"
import type { DeviceOverride } from "@iot-os/api-client"
import { durationEnd } from "@iot-os/ui/components/duration-picker"
import { durationLabel, overrideBy, overrideDurations, overrideEnds, overrideState, overrideUntil } from "./overrides"

const override = (values: Partial<DeviceOverride> = {}): DeviceOverride => ({
  uuid: "0f3e2d1c-4b5a-4c6d-8e7f-90a1b2c3d4e5",
  made: "platform",
  device: { uuid: "6a1f8a52-5a8e-4f4e-9d77-1c2b3d4e5f60", name: "L03 blind group east" },
  parameter_uuid: "3c4d5e6f-7a8b-4c9d-8e0f-1a2b3c4d5e6f",
  parameter_key: "mode",
  parameter_name: "Mode",
  value_label: null,
  automatic_label: null,
  value: 1,
  automatic: 0,
  made_by: { user_id: 7, name: "Ada" },
  automation: null,
  command_uuid: "7b2e9c41-0d3f-4a5b-8c6d-9e0f1a2b3c4d",
  started_at: "2026-12-01T10:00:00.000000Z",
  seen_at: null,
  release_at: "2026-12-01T14:00:00.000000Z",
  releasing: false,
  release_failed_at: null,
  release_failure: null,
  released_at: null,
  ended: null,
  released_by: null,
  can_release: true,
  ...values,
})

describe("overrides", () => {
  it("offers the four durations, the fixed ones with a length", () => {
    expect(overrideDurations.map((option) => [option.value, option.seconds])).toEqual([
      ["one_hour", 3600],
      ["four_hours", 14400],
      ["next_morning", undefined],
      ["until_released", undefined],
    ])
    expect(durationLabel("four_hours")).toBe("4 hours")
  })

  it("says where an override stands", () => {
    expect(overrideState(override())).toBe("overridden")
    expect(overrideState(override({ releasing: true }))).toBe("releasing")
    expect(overrideState(override({ release_failed_at: "2026-12-01T14:00:30.000000Z" }))).toBe("not_released")
    expect(overrideState(override({ made: "building", uuid: null, made_by: null, started_at: null }))).toBe("at_building")
    expect(overrideState(override({ released_at: "2026-12-01T14:00:40.000000Z", ended: "duration" }))).toBe("duration")
  })

  it("names who made it, and nobody for one made at the building", () => {
    expect(overrideBy(override())).toBe("Ada")
    expect(overrideBy(override({ made_by: null }))).toBe("Former user")
    expect(overrideBy(override({ made: "building", made_by: null }))).toBe("At the building")
    expect(overrideBy(override({ automation: { uuid: "f0000000-0000-4000-8000-000000000001", name: "Shade the west side" } }))).toBe("Shade the west side, approved by Ada")
  })

  it("says when it goes back", () => {
    expect(overrideUntil(override({ release_at: null }))).toBe("Until released")
    expect(overrideUntil(override({ made: "building", release_at: null }))).toBe("Until somebody puts it back")
    expect(overrideUntil(override({ release_failed_at: "2026-12-01T14:00:30.000000Z" }))).toMatch(/^Was due /)
    expect(overrideUntil(override())).not.toMatch(/^Was due /)
  })

  it("says when it goes back in a few words beside a control", () => {
    const now = new Date(2026, 11, 1, 10, 0).getTime()
    const at = (hours: number) => new Date(now + hours * 3_600_000).toISOString()
    expect(overrideEnds(override({ release_at: null }), now)).toBe("until released")
    expect(overrideEnds(override({ release_at: at(4) }), now)).toBe("until 14:00")
    expect(overrideEnds(override({ release_at: at(20) }), now)).toMatch(/^until \D+ 06:00$/)
    expect(overrideEnds(override({ release_at: at(24 * 30) }), now)).toContain("2026")
    expect(overrideEnds(override({ release_at: at(-1), release_failed_at: at(-1) }), now)).toBe("was due 09:00")
  })

  it("names the day when a duration ends on another one", () => {
    const now = new Date(2026, 11, 1, 22, 30).getTime()
    expect(durationEnd(3600, now)).toBe("23:30")
    expect(durationEnd(86400, now)).toMatch(/^\D+ 22:30$/)
  })
})
