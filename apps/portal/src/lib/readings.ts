import { useRef } from "react";
import { useQueries } from "@tanstack/react-query";
import type { ReadingsPage } from "@iot-os/api-client";

/** What a list knows about readings: not asked yet, cannot be read now, or each row's. */
export type KnownReadings<T> = { state: "asking" | "unavailable" | "known"; of: Map<string, T> };

/** The API takes this many rows in one request. */
const BATCH = 100;

/**
 * The newest readings of a list's rows, asked for after the list itself and every 15 seconds
 * (spec 056, FR-040), so that a list never waits for them.
 */
export function useListReadings<T extends object>({
  name,
  org,
  uuids,
  ask,
  keyOf,
}: {
  /** The query key's first part, such as "device-readings". */
  name: string;
  org: string;
  uuids: string[];
  ask: (uuids: string[], signal: AbortSignal) => Promise<ReadingsPage<T>>;
  keyOf: (reading: T) => string;
}): KnownReadings<T> {
  const batches = Array.from({ length: Math.ceil(uuids.length / BATCH) }, (_, index) => uuids.slice(index * BATCH, (index + 1) * BATCH));
  const answers = useQueries({
    queries: batches.map((batch) => ({
      queryKey: [name, org, ...batch],
      queryFn: ({ signal }: { signal: AbortSignal }) => ask(batch, signal),
      refetchInterval: 15_000,
      retry: false,
    })),
  });
  // A longer list is another question. Rows that were there keep what was last known of them meanwhile.
  const last = useRef(new Map<string, T>());
  const of = new Map(uuids.flatMap((uuid) => (last.current.has(uuid) ? [[uuid, last.current.get(uuid)!] as const] : [])));
  for (const reading of answers.flatMap((answer) => answer.data?.data ?? [])) of.set(keyOf(reading), reading);
  last.current = of;
  return {
    state: answers.some((answer) => answer.isPending)
      ? "asking"
      : answers.some((answer) => answer.isError || !answer.data?.meta?.readings_available)
        ? "unavailable"
        : "known",
    of,
  };
}
