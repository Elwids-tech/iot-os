import type { DashboardWidget, DeviceProfileParameter } from "@iot-os/api-client"
import { markOf } from "../profiles/marks"

/*
 * The ready-made cards of a Stat panel (spec 050, ADR-076). A preset is data: which readings of
 * one device it shows, and in what words. The rows layout draws it. Another kind of device is
 * another entry here, with its readings in apps/api-go/domain/dashboards/presets.go.
 */
export type Preset = NonNullable<DashboardWidget["config"]["preset"]>

/** What each unit is in the first one that is 1, as the unit catalogue has it. */
export const QUANTITIES = {
  energy: { Wh: 1, kWh: 1000, MWh: 1e6, GWh: 1e9, J: 1 / 3600, kJ: 1 / 3.6, MJ: 1000 / 3.6, GJ: 1e6 / 3.6, BTU: 0.293071070172222 },
  current: { mA: 0.001, A: 1, kA: 1000 },
  voltage: { mV: 0.001, V: 1, kV: 1000 },
  apparent_power: { VA: 1, kVA: 1000, MVA: 1e6 },
} satisfies Record<string, Record<string, number>>
export type Quantity = keyof typeof QUANTITIES

/** Compares one row's readings across the groups. `{name}`, `{percent}`, `{others}` and `{since}` are filled in. */
export type Comparison = {
  /** From how many percent off the average a group is named, unless the panel says otherwise. */
  limit: number
  /** How long it must have been past the limit, in minutes. */
  after: number
  /** In the quantity's unit: under `none` a group has nothing, from `load` it has some, and under `from` on average they are not compared. */
  none: number
  load: number
  from: number
  /** What the editor calls it. */
  setting: string
  settingHelp: string
  words: {
    idle: string
    light: string
    missing: string
    /** After "While" or a time: what the others do, for one and for several. */
    whileOne: string
    whileOthers: string
    even: string
    within: string
    less: string
    more: string
  }
}

export type PresetDefinition = {
  name: string
  description: string
  size: { w: number; h: number }
  /** The device, as the editor asks for it. */
  device: string
  deviceHelp: string
  /** A counter of the whole device: its use today and this month, and its own total as small print. */
  use?: { quantity: Quantity; total: string; unmarked: string }
  /**
   * Each is one reading per group; the first is what the card cannot do without, and its groups
   * are the columns. A device without groups marks them as its total and has one column.
   */
  rows: { label: string; quantity: Quantity; bar?: boolean }[]
  comparison?: Comparison
  /** A figure of the whole device: a reading marked as its total, else two rows multiplied and added up. */
  figures: { label: string; quantity: Quantity; product?: { of: [Quantity, Quantity]; unit: string } }[]
  unmarked: { title: string; text: string }
}

export const PRESETS: Record<Preset, PresetDefinition> = {
  energy_meter: {
    name: "Energy meter",
    description: "Use today, each phase and apparent power.",
    size: { w: 4, h: 11 },
    device: "Meter",
    deviceHelp: "The card shows the readings this device's profile marks: a group for each phase, and the totals.",
    use: { quantity: "energy", total: "Meter total", unmarked: "No energy total marked" },
    rows: [
      { label: "Current", quantity: "current", bar: true },
      { label: "Voltage", quantity: "voltage" },
    ],
    comparison: {
      limit: 10,
      after: 10,
      none: 0.1,
      load: 1,
      from: 2,
      setting: "Say when phases are uneven",
      settingHelp: "Turn it off for a meter whose loads are single-phase. A phase without current is always shown.",
      words: {
        idle: "No load{since}. The meter is reporting.",
        light: "Too little current to compare the phases.",
        missing: "{name} has no current",
        whileOne: "{others} carries load",
        whileOthers: "{others} carry load",
        even: "Phases are even, within {percent}",
        within: "Phases are within {percent} of the average",
        less: "{name} carries {percent} less than the average",
        more: "{name} carries {percent} more than the average",
      },
    },
    figures: [{ label: "Apparent power now", quantity: "apparent_power", product: { of: ["current", "voltage"], unit: "kVA" } }],
    unmarked: {
      title: "Phases are not marked",
      text: "The device profile does not say which reading is the current of each phase, or marks two readings as the same one. In the profile, under Parameters, give each phase's current a group such as L1, or mark it as the whole device if there is only one. Publish the profile, then put the new version on this device.",
    },
  },
}

export const PRESET_KEYS = Object.keys(PRESETS) as Preset[]

/** More groups than this do not fit side by side. */
const MAX_GROUPS = 8

type Parameter = DeviceProfileParameter
/** The readings of one device that a preset shows. */
export type Found = {
  groups: string[]
  use?: Parameter
  /** One reading per group for each row; a row no group has is left out. */
  rows: { label: string; quantity: Quantity; bar?: boolean; readings: (Parameter | undefined)[] }[]
  figures: (Parameter | undefined)[]
}

const measures = (parameter: Parameter, quantity: Quantity, counter = false) =>
  Object.hasOwn(QUANTITIES[quantity], parameter.unit ?? "") && (parameter.kind === "counter") === counter

/**
 * What the profile marks for this preset, or null when it does not mark the first row, leaves
 * a group out of it, or marks two readings as the same one: nothing is guessed. Groups stand in the profile's order.
 */
export function findReadings(preset: PresetDefinition, parameters: Parameter[]): Found | null {
  let twice = false
  const total = (quantity: Quantity, counter = false) => {
    const found = parameters.filter((one) => markOf(one) === "total" && measures(one, quantity, counter))
    twice ||= found.length > 1
    return found[0]
  }
  // A device without groups, such as a single-phase meter, has one column without a name.
  const whole = !parameters.some((one) => typeof markOf(one) === "object" && measures(one, preset.rows[0].quantity))
  const grouped = preset.rows.map((row) => {
    const found = new Map<string, Parameter>()
    for (const one of parameters) {
      const mark = markOf(one)
      if (!mark || (mark === "total") !== whole || !measures(one, row.quantity)) continue
      const group = mark === "total" ? "" : mark.group
      twice ||= found.has(group)
      found.set(group, one)
    }
    return found
  })
  const groups = [...(grouped[0]?.keys() ?? [])]
  // A phase with a voltage and no current is a mark that was forgotten, not a smaller meter.
  const partial = grouped.some((row) => [...row.keys()].some((group) => !groups.includes(group)))
  const found: Found = {
    groups,
    use: preset.use && total(preset.use.quantity, true),
    rows: preset.rows.map((row, index) => ({ ...row, readings: groups.map((group) => grouped[index].get(group)) })).filter((row) => row.readings.some(Boolean)),
    figures: preset.figures.map((figure) => total(figure.quantity)),
  }
  return twice || partial || !groups.length || groups.length > MAX_GROUPS ? null : found
}

/** Whether enough is marked to offer the card unasked: its first row and another of its readings. */
export const offered = (found: Found) => found.rows.length > 1 || Boolean(found.use) || found.figures.some(Boolean)

/** The readings in the card's order. */
export const listed = (found: Found): Parameter[] =>
  [found.use, ...found.rows.flatMap((row) => row.readings), ...found.figures].filter((one) => one !== undefined)
