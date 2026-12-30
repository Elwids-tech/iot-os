import type { DeviceDetail, ReportDefinition, ReportMeasure } from "@iot-os/api-client"
import { appliedParameters } from "../dashboards/model"
import { useDevices } from "../dashboards/panelData"
import { devicesOf, kindOf, statesOf, type Kind, type MeasureFacts } from "./model"

const NOTHING: MeasureFacts = { kind: null, unit: null, states: [] }

export type Facts = {
  of: (measure: ReportMeasure | undefined) => MeasureFacts
  device: (uuid: string) => DeviceDetail | undefined
  name: (uuid: string) => string
  /** While the devices are read, and where one could not be. */
  loading: boolean
}

/** What the report's devices say of its measures: their kind, unit and states. */
export function useFacts(org: string, definition: ReportDefinition): Facts {
  const devices = devicesOf(definition)
  const read = useDevices(org, devices)
  const device = (uuid: string) => read(uuid)?.data
  return {
    device,
    name: (uuid) => device(uuid)?.name ?? "A device",
    loading: devices.some((uuid) => read(uuid)?.isPending),
    of: (measure) => {
      const known = (measure?.readings ?? []).flatMap((reading) => appliedParameters(device(reading.device_uuid)).find((parameter) => parameter.uuid === reading.parameter_uuid) ?? [])
      if (!known.length) return NOTHING
      const states = known.flatMap(statesOf)
      return { kind: kindOf(known[0]), unit: known[0].unit, states: kindOf(known[0]) === "state" ? states.filter((state, i) => states.findIndex((one) => one.value === state.value) === i) : [] }
    },
  }
}

export type ReadingOption = { key: string; label: string; kind: Kind; unit: string | null; readings: ReportMeasure["readings"] }

/** What several devices report alike: one reading of each, of one name, kind and unit. */
export function readingOptions(devices: DeviceDetail[]): ReadingOption[] {
  const options = new Map<string, ReadingOption>()
  for (const device of devices)
    for (const parameter of appliedParameters(device)) {
      const kind = kindOf(parameter)
      if (!kind) continue
      const key = [kind, parameter.unit ?? "", parameter.label.trim().toLowerCase()].join("|")
      const option = options.get(key) ?? { key, label: parameter.label, kind, unit: parameter.unit, readings: [] }
      if (!option.readings.some((reading) => reading.device_uuid === device.uuid)) option.readings.push({ device_uuid: device.uuid, parameter_uuid: parameter.uuid })
      options.set(key, option)
    }
  return [...options.values()].sort((a, b) => b.readings.length - a.readings.length || a.label.localeCompare(b.label))
}

/** The readings of a device that a measure can take: of its kind and unit. */
export const readingsLike = (device: DeviceDetail | undefined, facts: MeasureFacts) =>
  appliedParameters(device).filter((parameter) => kindOf(parameter) === facts.kind && parameter.unit === facts.unit)
