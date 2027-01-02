import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import type { AlertReading } from "@iot-os/api-client";
import { errorMessage } from "../components/forms";
import { api } from "../lib/api";
import { useListReadings, type KnownReadings } from "../lib/readings";
import { alertTitle, type AlertRow } from "./model";
import { acknowledgeListed, plural, refreshAlerts, rowAlerts } from "./shared";

/* What a phone's Home and its list of alerts both do with rows (spec 056). */

/** What the rows' automations watch and its value now. */
export const useAlertReadings = (org: string, rows: AlertRow[]): KnownReadings<AlertReading> =>
  useListReadings({
    name: "alert-readings",
    org,
    uuids: rows.filter(({ alert }) => alert.kind === "workflow" && alert.condition === "active").map(({ alert }) => alert.uuid),
    ask: (uuids, signal) => api.alertReadings(org, uuids, signal),
    keyOf: (reading) => reading.alert_uuid,
  });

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
