import type { DashboardSource, DashboardWidget, DeviceProfileParameter, StateLayout } from "@iot-os/api-client"
import type { StateChoice } from "./StateColorsSection"
import { displayStates, type StateLabel } from "./profileDisplay"

/**
 * What the states of a reading are called on a panel, and which of them count as running
 * (spec 051, ADR-077). Sensors differ, so neither follows from the reading's name.
 */

export const STATE_LAYOUTS = ["board", "wall"] as const satisfies readonly StateLayout[]
export const LAYOUT_NAMES: Record<StateLayout, string> = { board: "State board", wall: "State wall" }
/** A board's periods, the usual one first; the server accepts the same. */
export const BOARD_PERIODS = ["dashboard", "today", "7d", "month"] as const
/** The most readings on one board or wall; the server accepts the same. */
export const MAX_BOARD_READINGS = 30

type Named = Pick<DashboardSource, "state_labels">

/** The profile's names for the states, then the panel's own for the ones the profile does not name. */
export function sourceStates(source: Named, parameter?: Pick<DeviceProfileParameter, "display">): StateLabel[] {
  return withPanelNames(displayStates(parameter), source)
}
export function withPanelNames(profile: StateLabel[], source: Named): StateLabel[] {
  const own = (source.state_labels ?? []).filter((one) => !profile.some((state) => state.value === one.value))
  return own.length ? [...profile, ...own] : profile
}

/** What counts as running when the panel does not say: on, or the states the profile calls good. */
export function usualRunning(parameter?: Pick<DeviceProfileParameter, "data_type" | "display">): (string | boolean)[] {
  if (parameter?.data_type === "boolean") return [true]
  return displayStates(parameter).flatMap(({ value, tone }) => (tone === "good" && typeof value === "string" ? [value] : []))
}

export const runningValues = (source: Pick<DashboardSource, "running_values" | "data_type">, parameter?: DeviceProfileParameter) =>
  source.running_values?.length ? source.running_values : usualRunning(parameter ?? { data_type: source.data_type as DeviceProfileParameter["data_type"], display: null })

type Config = DashboardWidget["config"]
/** Another layout for the same readings. Only a board has an order and a period, and timelines have neither they nor a text size. */
export function withStateLayout(config: Config, layout: StateLayout | undefined): Config {
  const { layout: _was, order, period, text_size, ...rest } = config
  if (!layout) return rest
  return { ...rest, layout, ...(text_size ? { text_size } : {}), ...(layout === "board" && order ? { order } : {}), ...(layout === "board" && period ? { period } : {}) }
}

const listed = (choices: StateChoice[]) => JSON.stringify(choices.filter((one) => one.listed).map((one) => one.value))
/** Whether two readings have the same states, so that what is said of one can be said of the other. */
export const sameStates = (a: StateChoice[], b: StateChoice[]) => listed(a) === listed(b) && a.some((one) => one.listed)
