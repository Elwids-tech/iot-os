import { useQueries, useQuery } from "@tanstack/react-query"
import type { DeviceDetail, Measurement } from "@iot-os/api-client"
import { api } from "../lib/api"
import { telemetryRequest } from "../dashboards/requests"

/* What a device's page reads on every screen: its latest values and their trends. */

export const ranges = {
  "15m": { label: "15 min", ms: 900_000 },
  "1h": { label: "1 h", ms: 3_600_000 },
  "6h": { label: "6 h", ms: 21_600_000 },
  "24h": { label: "24 h", ms: 86_400_000 },
  "7d": { label: "7 d", ms: 604_800_000 },
}
/** The readings a person chose to chart, and how to change them; undefined until they choose. */
export type Charting = [string[] | undefined, (parameterUuids: string[]) => void]
export type Range = keyof typeof ranges
export type Point = { time: number; value: number }

/** Readings of one report can be a few minutes apart; one further behind than this says so. */
const LAG_MS = 5 * 60_000

export const numericReading = (r: Measurement) => ["number", "integer"].includes(r.data_type)

/** Latest readings of the applied (else last working) configuration; one shared request. */
export function useLatest(org: string, device: DeviceDetail) {
  const configuration = device.applied_configuration_uuid ?? device.last_applied_configuration_uuid
  return useQuery({
    queryKey: ["device-latest", org, device.uuid, configuration, device.lifecycle],
    queryFn: () => api.deviceLatest(org, device.uuid),
    enabled: Boolean(configuration),
    refetchInterval: 5000,
    refetchIntervalInBackground: false,
  })
}

/** What the readings have in common: when the newest came in, and one reason behind every bad one. */
export function aboutReadings(readings: Measurement[]) {
  const newest = readings.reduce<string | null>(
    (latest, r) => (!latest || Date.parse(r.observed_at) > Date.parse(latest) ? r.observed_at : latest),
    null,
  )
  return {
    newest,
    /** Said once over the readings instead of beside each. */
    shared:
      readings.length > 1 &&
      readings[0].quality !== "good" &&
      readings.every((r) => r.quality === readings[0].quality && r.diagnostic === readings[0].diagnostic)
        ? readings[0]
        : null,
    lags: (r: Measurement) => newest !== null && Date.parse(newest) - Date.parse(r.observed_at) > LAG_MS,
  }
}

/** The stored points of these readings over a range that ends now. */
export function useTrends(org: string, device: DeviceDetail, parameters: string[], range: Range) {
  const answers = useQueries({
    queries: parameters.map((uuid) => ({
      queryKey: ["device-trend", org, device.uuid, uuid, range],
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        telemetryRequest(signal, () => {
          const to = Date.now()
          return api.deviceHistory(
            org,
            device.uuid,
            {
              parameter_uuid: uuid,
              from: new Date(to - ranges[range].ms).toISOString(),
              to: new Date(to).toISOString(),
              max_points: 120,
            },
            signal,
          )
        }),
      staleTime: 30_000,
      refetchInterval: 60_000,
      refetchIntervalInBackground: false,
    })),
  })
  const of = <T>(uuid: string, read: (answer: (typeof answers)[number]) => T) => {
    const answer = answers[parameters.indexOf(uuid)]
    return answer && read(answer)
  }
  return {
    points: new Map<string, Point[]>(
      parameters.map((uuid, index) => [
        uuid,
        (answers[index]?.data ?? [])
          .flatMap((series) => series.points)
          .map((p) => ({ time: Date.parse(p.at), value: Number(p.value) }))
          .filter((p) => Number.isFinite(p.value))
          .sort((a, b) => a.time - b.time),
      ]),
    ),
    pending: (uuid: string) => of(uuid, (answer) => answer.isPending) ?? false,
    failed: (uuid: string) => of(uuid, (answer) => answer.isError) ?? false,
  }
}
