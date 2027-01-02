import { useState } from "react";
import { keepPreviousData, useQueries, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { errorMessage } from "../components/forms";
import { api } from "../lib/api";
import type { KnownReadings } from "./AlertRow";
import { alertTitle, type AlertRow } from "./model";
import { acknowledgeListed, plural, refreshAlerts, rowAlerts } from "./shared";

/* What a phone's Home and its list of alerts both do with rows (spec 056). */

/** What the rows' automations watch and its value now, asked for after the list (FR-040). */
export function useAlertReadings(org: string, rows: AlertRow[]): KnownReadings {
  const uuids = rows.filter(({ alert }) => alert.kind === "workflow" && alert.condition === "active").map(({ alert }) => alert.uuid);
  const batches = Array.from({ length: Math.ceil(uuids.length / 100) }, (_, index) => uuids.slice(index * 100, index * 100 + 100));
  const answers = useQueries({
    queries: batches.map((batch) => ({
      queryKey: ["alert-readings", org, ...batch],
      queryFn: ({ signal }: { signal: AbortSignal }) => api.alertReadings(org, batch, signal),
      refetchInterval: 15_000,
      retry: false,
      placeholderData: keepPreviousData,
    })),
  });
  return {
    state: answers.some((answer) => answer.isPending)
      ? "asking"
      : answers.some((answer) => answer.isError || !answer.data?.meta?.readings_available)
        ? "unavailable"
        : "known",
    of: new Map(answers.flatMap((answer) => answer.data?.data ?? []).map((reading) => [reading.alert_uuid, reading])),
  };
}

/**
 * Acknowledges one row's alerts, of the list `listed` asks for. The row moves when the API has
 * answered, and says so when it refused (SC-007). Resolves to whether it was acknowledged.
 */
export function useRowAcknowledge(org: string, listed: URLSearchParams) {
  const cache = useQueryClient();
  const [busy, setBusy] = useState<string[]>([]);
  const [problems, setProblems] = useState<Record<string, string>>({});
  async function acknowledge(row: AlertRow) {
    setBusy((keys) => [...keys, row.key]);
    setProblems(({ [row.key]: _, ...others }) => others);
    try {
      const total = await acknowledgeListed(org, await rowAlerts(org, row, listed));
      toast.success(total > 1 ? `Acknowledged ${plural(total, "alert")}.` : `Acknowledged ${alertTitle(row.alert)}.`);
      await refreshAlerts(cache, org);
      return true;
    } catch (error) {
      setProblems((current) => ({ ...current, [row.key]: `Not acknowledged. ${errorMessage(error)}` }));
      void refreshAlerts(cache, org);
      return false;
    } finally {
      setBusy((keys) => keys.filter((key) => key !== row.key));
    }
  }
  return { busy, problems, acknowledge };
}
