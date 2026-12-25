import { describe, expect, it, vi } from "vitest"
import type { DashboardSource, DashboardWidget, DeviceThresholds, EffectiveThreshold } from "@iot-os/api-client"
import { NEUTRAL, TONE_BANDS } from "./model"
import { followNewSources, followedDevices, followedSource, followedWidget } from "./thresholds"

vi.mock("../lib/api", () => ({ api: {} }))

const source = (extra: Partial<DashboardSource> = {}): DashboardSource => ({
  device_uuid: "d1",
  parameter_uuid: "temperature",
  label: "Temperature",
  unit: "°C",
  data_type: "number",
  precision: null,
  color: "#3987e5",
  base: { label: "Mine", color: "#123456" },
  thresholds: [{ value: 3, label: "Own", color: "#654321" }],
  ...extra,
})

const effective = (extra: Partial<EffectiveThreshold> = {}): EffectiveThreshold => ({
  parameter_uuid: "temperature",
  parameter_key: "temperature",
  parameter_label: "Temperature",
  set_uuid: "s1",
  source: "profile",
  kind: "numeric",
  unit: "°C",
  unit_changed: false,
  definition: {
    ranges: [
      { key: "r3", from: 8, label: "Too warm", level: "critical", alert: true },
      { key: "r1", from: null, label: "Normal", level: "normal", alert: false },
      { key: "r2", from: 5, label: "Warm", level: "warning", alert: true },
    ],
  },
  ...extra,
})

describe("followedSource", () => {
  it("draws the reading's ranges with the default colour of each level", () => {
    const followed = followedSource(source({ follow_thresholds: true }), effective())

    expect(followed.base).toEqual({ label: "Normal", color: TONE_BANDS.good })
    expect(followed.thresholds).toEqual([
      { value: 5, label: "Warm", color: TONE_BANDS.warning },
      { value: 8, label: "Too warm", color: TONE_BANDS.critical },
    ])
  })

  it("uses the range's own colour in place of its level's", () => {
    const own = effective()
    own.definition.ranges![0].color = "#aa00aa"
    const followed = followedSource(source({ follow_thresholds: true }), own)

    expect(followed.thresholds.map((t) => t.color)).toEqual([TONE_BANDS.warning, "#aa00aa"])
  })

  it("uses the panel's colour for a range and nothing else of its own", () => {
    const followed = followedSource(source({ follow_thresholds: true, range_colors: [{ key: "r2", color: "#3b82f6" }] }), effective())

    expect(followed.thresholds.map((t) => t.color)).toEqual(["#3b82f6", TONE_BANDS.critical])
    expect(followed.thresholds.map((t) => t.value)).toEqual([5, 8])
  })

  it("leaves a source that does not follow as it is", () => {
    const own = source()

    expect(followedSource(own, effective())).toBe(own)
  })

  it("shows no ranges when the reading has none, or its unit has changed", () => {
    for (const none of [undefined, effective({ unit_changed: true })]) {
      const followed = followedSource(source({ follow_thresholds: true }), none)

      expect(followed.base).toEqual(NEUTRAL)
      expect(followed.thresholds).toEqual([])
    }
  })

  it("colours the states of an on/off reading by their level", () => {
    const followed = followedSource(
      source({ follow_thresholds: true, data_type: "boolean", thresholds: [] }),
      effective({
        kind: "values",
        unit: null,
        definition: {
          values: [
            { value: "true", label: "Open", level: "critical", alert: true },
            { value: "false", label: "Closed", level: "normal", alert: false },
          ],
        },
      }),
    )

    expect(followed.state_colors).toEqual([
      { value: true, color: TONE_BANDS.critical },
      { value: false, color: TONE_BANDS.good },
    ])
    expect(followed.thresholds).toEqual([])
  })
})

describe("followedWidget", () => {
  const widget = (sources: DashboardSource[]) => ({ id: "w", type: "status", title: "T", config: { sources } }) as unknown as DashboardWidget

  it("asks only for devices whose sources follow", () => {
    const sources = [source({ follow_thresholds: true }), source({ device_uuid: "d2" }), source({ parameter_uuid: "humidity", follow_thresholds: true })]

    expect(followedDevices(widget(sources))).toEqual(["d1"])
  })

  it("gives each device its own ranges", () => {
    const rows: DeviceThresholds[] = [
      { device_uuid: "d1", thresholds: [effective()] },
      { device_uuid: "d2", thresholds: [effective({ source: "device", definition: { ranges: [{ from: null, label: "Flowers", level: "normal", alert: false }] } })] },
    ]
    const followed = followedWidget(widget([source({ follow_thresholds: true }), source({ device_uuid: "d2", follow_thresholds: true })]), rows)

    expect(followed.config.sources.map((s) => s.base.label)).toEqual(["Normal", "Flowers"])
    expect(followed.config.sources.map((s) => s.thresholds.length)).toEqual([2, 0])
  })

  it("is the same panel when nothing follows", () => {
    const own = widget([source()])

    expect(followedWidget(own, [])).toBe(own)
  })
})

describe("followNewSources", () => {
  const panel = (type: string) => ({ id: "w", type, title: "T", config: { sources: [source(), source({ parameter_uuid: "humidity" })] } }) as unknown as DashboardWidget
  const rows: DeviceThresholds[] = [{ device_uuid: "d1", thresholds: [effective()] }]

  it("makes a new panel follow the readings that have thresholds", () => {
    const sources = followNewSources(panel("gauge"), rows).config.sources

    expect(sources.map((s) => s.follow_thresholds)).toEqual([true, undefined])
    expect(sources[0].thresholds).toEqual([])
    expect(sources[1].thresholds).toHaveLength(1)
  })

  it("leaves panels that draw no ranges alone", () => {
    for (const type of ["consumption", "controls", "state_history"]) {
      const own = panel(type)

      expect(followNewSources(own, rows)).toBe(own)
    }
  })
})
