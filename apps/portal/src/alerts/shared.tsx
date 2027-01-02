import type { QueryClient } from "@tanstack/react-query";
import type { Alert as AlertItem, ConnectivityAlert } from "@iot-os/api-client";
import { ApiError } from "@iot-os/api-client";
import { StatusMark } from "@iot-os/ui/components/status-mark";
import { statusOf } from "@iot-os/ui/lib/status";
import { api } from "../lib/api";
import { devicePath, gatewayPath } from "../devices/shared";
import { alertBellKeys } from "./bell/model";
import { alertCondition, sameSubject, subjectQuery, type AlertRow } from "./model";

export const conditionMark = (alert: AlertItem) => {
  const { tone, label } = statusOf(alertCondition(alert), "alert");
  return <StatusMark tone={tone}>{label}</StatusMark>;
};
export const plural = (count: number, one: string, many = `${one}s`) =>
  `${count.toLocaleString()} ${count === 1 ? one : many}`;

/**
 * Every alert of a connectivity alert's source (its kind and subject) that matches `filters`.
 * The alerts API filters by device, so the subject is matched here.
 */
export async function subjectAlerts(org: string, alert: ConnectivityAlert, filters: Record<string, string> = {}) {
  const found: AlertItem[] = [];
  for (let page = 1, last = 1; page <= last; page++) {
    const query = subjectQuery(alert);
    for (const [key, value] of Object.entries(filters)) query.set(key, value);
    query.set("per_page", "100");
    query.set("page", String(page));
    const result = await api.alerts(org, query.toString());
    found.push(...result.data.filter((item) => sameSubject(item, alert)));
    last = result.meta.last_page;
  }
  return found;
}
/** Acknowledges listed alerts, 500 at a time as the API allows; resolves to how many were new. */
export async function acknowledgeListed(org: string, uuids: string[]) {
  let total = 0;
  for (let index = 0; index < uuids.length; index += 500)
    total += (await api.acknowledgeAlerts(org, { alert_uuids: uuids.slice(index, index + 500) })).acknowledged;
  return total;
}
/**
 * The unacknowledged alerts a row stands for, by the filters of the list it is in, so that
 * acknowledging one never reaches an alert the list leaves out, nor one this person may not
 * acknowledge: a refusal of one refuses them all.
 */
export async function rowAlerts(org: string, { alert, source }: AlertRow, listed: URLSearchParams) {
  if (!source || (source.unacknowledged === 1 && !alert.acknowledged_at)) return [alert.uuid];
  const query = new URLSearchParams(listed);
  query.set("acknowledged", "0");
  query.set("per_page", "100");
  if (alert.kind === "workflow") {
    query.set("workflow", alert.workflow_uuid);
    query.set("device", alert.device_uuid);
  } else {
    const subject = subjectQuery(alert);
    query.delete("kind[]");
    query.append("kind[]", alert.kind);
    // A gateway or connection is found through a device it lists.
    if (!query.has("device") && subject.has("device")) query.set("device", subject.get("device")!);
  }
  const found: string[] = [];
  for (let page = 1, last = 1; page <= last; page++) {
    query.set("page", String(page));
    const result = await api.alerts(org, query.toString());
    found.push(...result.data.filter((item) => sameSubject(item, alert) && item.may_acknowledge !== false).map((item) => item.uuid));
    last = result.meta.last_page;
  }
  return found;
}
/** After acknowledging: the lists, the alert, the number on the Alerts tab, and Home's counts. */
export const refreshAlerts = (cache: QueryClient, org: string) =>
  Promise.all(
    [["alerts", org], ["alert", org], alertBellKeys.summary(org), ["overview", org]].map((queryKey) => cache.invalidateQueries({ queryKey })),
  );
/** Gone, or no longer yours to see: either way the alert page shows nothing about it. */
export const isNotFound = (error: unknown) =>
  error instanceof ApiError && (error.status === 404 || error.status === 403);


/** Clock time for today, date and time otherwise. */
export const clock = (iso: string) => {
  const date = new Date(iso);
  const today = date.toDateString() === new Date().toDateString();
  return date.toLocaleString(
    undefined,
    today
      ? { hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23" }
      : { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23" },
  );
};

/**
 * Where a connectivity alert's subject lives in the portal; null for another organization's
 * gateway that serves the alert's devices, which is named only (spec 031).
 */
export const subjectPath = (org: string, subject: ConnectivityAlert["subject"]) =>
  subject.uuid === null
    ? null
    : subject.type === "device"
      ? devicePath(org, subject.uuid)
      : subject.type === "gateway"
        ? gatewayPath(org, subject.uuid)
        : `/organizations/${encodeURIComponent(org)}/adapters/${encodeURIComponent(subject.uuid)}`;
