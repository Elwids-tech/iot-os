import { useMemo } from "react"
import { useQueries, useQuery } from "@tanstack/react-query"
import type {
  DashboardSource,
  DashboardWidget,
  DeviceThresholds,
  EffectiveThreshold,
  ThresholdLevel,
} from "@iot-os/api-client"
import { api } from "../lib/api"
import { createLimitBatcher } from "./alertLimits"
import { LEVEL_COLORS, NEUTRAL } from "./model"

/**
 * A panel that follows its reading's thresholds (spec 048): the ranges, names and
 * colours come from the thresholds in force for each device, and the panel adds only
 * the colours it draws differently. Everything a panel draws from `base`, `thresholds` and
 * `state_colors` is filled in here, so the panels themselves need not know.
 */

/** A followed range's colour on this panel: the panel's, else the range's own, else its level's. */
export function rangeColor(source: Pick<DashboardSource, "range_colors">, id: string, row: { level: ThresholdLevel; color?: string }) {
  return source.range_colors?.find((chosen) => chosen.key === id)?.color ?? row.color ?? LEVEL_COLORS[row.level]
}

/** `source` as a panel draws it, given what applies to its device and reading. */
export function followedSource(source: DashboardSource, effective?: EffectiveThreshold): DashboardSource {
  if (!source.follow_thresholds) return source
  // Ranges written in another unit than the reading now has would mislead.
  const definition = effective && !effective.unit_changed ? effective.definition : {}
  const ranges = [...(definition.ranges ?? [])].sort((a, b) => (a.from ?? -Infinity) - (b.from ?? -Infinity))
  const lowest = ranges.find((range) => range.from === null)
  return {
    ...source,
    base: lowest ? { label: lowest.label, color: rangeColor(source, lowest.key ?? "", lowest) } : { ...NEUTRAL },
    thresholds: ranges.flatMap((range) =>
      range.from === null ? [] : [{ value: range.from, label: range.label, color: rangeColor(source, range.key ?? "", range) }],
    ),
    ...(definition.values
      ? {
          state_colors: definition.values.map((state) => ({
            value: source.data_type === "boolean" ? state.value === "true" : state.value,
            color: rangeColor(source, state.value, state),
          })),
        }
      : {}),
  }
}

/** The devices a panel needs thresholds for, in order, once each. */
export function followedDevices(widget: DashboardWidget): string[] {
  return [...new Set((widget.config.sources ?? []).filter((source) => source.follow_thresholds).map((source) => source.device_uuid))]
}

export function followedWidget(widget: DashboardWidget, rows: DeviceThresholds[]): DashboardWidget {
  if (!followedDevices(widget).length) return widget
  const sources = widget.config.sources.map((source) =>
    followedSource(
      source,
      rows.find((row) => row.device_uuid === source.device_uuid)?.thresholds.find((t) => t.parameter_uuid === source.parameter_uuid),
    ),
  )
  return { ...widget, config: { ...widget.config, sources } }
}

/** One request for the devices of every panel that asks within the same moment. */
const askThresholds = createLimitBatcher<DeviceThresholds>((org, ids) => api.effectiveThresholds(org, ids))

/** The panel types that draw a reading's ranges, so can follow them. */
export const FOLLOWING_TYPES: DashboardWidget["type"][] = ["status", "gauge", "timeseries", "table", "state_history"]

/** Whether this reading's thresholds give a panel of this type anything to draw. */
export function followable(type: DashboardWidget["type"], effective?: EffectiveThreshold): boolean {
  if (!effective || effective.unit_changed || !FOLLOWING_TYPES.includes(type)) return false
  return type === "state_history" ? effective.kind === "values" : effective.kind === "numeric"
}

/** A new panel's sources follow their reading wherever it has thresholds (FR-013). */
export function followNewSources(widget: DashboardWidget, rows: DeviceThresholds[]): DashboardWidget {
  let changed = false
  const sources = (widget.config.sources ?? []).map((source) => {
    const applies = rows.find((row) => row.device_uuid === source.device_uuid)?.thresholds.find((t) => t.parameter_uuid === source.parameter_uuid)
    if (!followable(widget.type, applies)) return source
    changed = true
    return { ...source, follow_thresholds: true, thresholds: [] }
  })
  return changed ? { ...widget, config: { ...widget.config, sources } } : widget
}

/** `widget` as it should be added: unchanged when the thresholds cannot be read. */
export async function followNewPanel(org: string, widget: DashboardWidget): Promise<DashboardWidget> {
  const devices = [...new Set((widget.config.sources ?? []).map((source) => source.device_uuid))]
  if (!devices.length || !FOLLOWING_TYPES.includes(widget.type)) return widget
  try {
    const rows = await Promise.all(devices.map((id) => askThresholds(org, id)))
    return followNewSources(widget, rows.flat())
  } catch {
    return widget
  }
}

export const THRESHOLDS_KEY = "dashboard-thresholds"

/** What applies to each of `deviceIds`, asked again while the panel is open. */
export function useEffectiveThresholds(org: string, deviceIds: string[]) {
  const session = useQuery({ queryKey: ["session"], queryFn: () => api.me(), staleTime: 60000, enabled: deviceIds.length > 0 })
  const mayView = session.data?.organizations.find((o) => o.uuid === org)?.capabilities?.devices?.view ?? false
  const queries = useQueries({
    queries: (mayView ? deviceIds : []).map((id) => ({
      queryKey: [THRESHOLDS_KEY, org, id],
      queryFn: () => askThresholds(org, id),
      refetchInterval: 45000,
      refetchIntervalInBackground: false,
      refetchOnWindowFocus: false,
      staleTime: 40000,
      retry: 1,
    })),
  })
  return queries.flatMap((query) => query.data ?? [])
}

/** The panel to draw: `widget` with its following sources filled in. */
export function useFollowedWidget(org: string, widget: DashboardWidget): DashboardWidget {
  const rows = useEffectiveThresholds(org, followedDevices(widget))
  // The panels rebuild their charts when the panel changes, so only when the ranges do.
  const found = JSON.stringify(rows)
  return useMemo(() => followedWidget(widget, JSON.parse(found) as DeviceThresholds[]), [widget, found])
}
