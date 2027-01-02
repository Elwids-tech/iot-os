import type {
  Alert,
  AlertKind,
  AlertReading,
  AlertSource,
  AlertTrigger,
  ConnectivityAlert,
  NotificationEvent,
  NotificationEventSource,
  ReadingNow,
  WorkflowAlert,
} from "@iot-os/api-client";
import { formatAge, formatNumber } from "@iot-os/ui/lib/format";
import { humanize, statusOf } from "@iot-os/ui/lib/status";
import { formatDuration, subjectId } from "../devices/model";

type Titled =
  | Pick<WorkflowAlert, "kind" | "workflow_name" | "device_name">
  | { kind: Exclude<AlertKind, "workflow">; subject: { name: string } };

/**
 * Workflow name plus the device, unless the name already carries it (geofence workflows embed
 * the device); a connectivity alert reads as its kind and subject ("Device offline — Freezer 2").
 */
export function alertTitle(alert: Titled) {
  if (alert.kind !== "workflow") return `${kindLabel(alert.kind)} — ${alert.subject.name}`;
  const device = alert.device_name?.trim();
  return device && !alert.workflow_name.toLowerCase().includes(device.toLowerCase())
    ? `${alert.workflow_name} — ${device}`
    : alert.workflow_name;
}

/** The kinds the alerts list filters on, in menu order. */
export const alertKinds: AlertKind[] = ["workflow", "device_offline", "gateway_offline", "connection_lost", "override_unreleased"];
export const kindLabel = (kind: AlertKind) => statusOf(kind, "alert_kind").label;

/** What the alert's condition reads as: a connectivity alert that monitoring ended is Stopped, not Cleared. */
export const alertCondition = (alert: Pick<Alert, "condition" | "stopped_reason">) =>
  alert.condition === "active" ? "active" : alert.stopped_reason ? "stopped" : "cleared";

/** Why a connectivity alert opened, and why it ended when monitoring stopped it. */
export function alertCause(alert: Pick<Alert, "cause" | "stopped_reason">) {
  const cause = alert.cause ? statusOf(alert.cause, "offline_cause").label : null;
  const stop = alert.stopped_reason ? statusOf(alert.stopped_reason, "offline_stop").label : null;
  return [cause, stop && `stopped: ${stop.toLowerCase()}`].filter(Boolean).join(" · ");
}

/** "15 min, automatic" or "1 h, set"; null when no threshold was in effect (still learning). */
export function thresholdText(alert: Pick<Alert, "threshold_seconds" | "threshold_automatic">) {
  if (alert.threshold_seconds === null) return null;
  return `${formatDuration(alert.threshold_seconds)}${alert.threshold_automatic ? ", automatic" : ", set"}`;
}

/** How an automatic threshold came about, in words. */
export function thresholdSource(
  alert: Pick<Alert, "threshold_automatic" | "reporting_interval_seconds" | "poll_interval_seconds">,
) {
  if (!alert.threshold_automatic) return "Set on the device or its profile";
  const reporting = alert.reporting_interval_seconds;
  const poll = alert.poll_interval_seconds;
  const from = reporting
    ? `3 × ${formatDuration(reporting)} reporting interval${poll ? ` + ${formatDuration(poll)} poll` : ""}`
    : "3 × reporting interval + poll interval";
  return `Automatic: ${from}, at least 15 min`;
}

/** "Active for 5 d" or "Cleared after 4 min"; the bare condition when a time is missing. */
export function alertDuration(
  alert: Pick<Alert, "activated_at" | "cleared_at">,
  now = Date.now(),
) {
  if (!alert.cleared_at)
    return alert.activated_at ? `Active for ${formatAge(alert.activated_at, now)}` : "Active";
  return alert.activated_at
    ? `Cleared after ${formatAge(alert.activated_at, Date.parse(alert.cleared_at))}`
    : "Cleared";
}

/** "for 5 d" beside an Active mark, "after 4 min" beside Cleared; empty when a time is missing. */
export function alertSpan(
  alert: Pick<Alert, "activated_at" | "cleared_at">,
  now = Date.now(),
) {
  if (!alert.activated_at) return "";
  return alert.cleared_at
    ? `after ${formatAge(alert.activated_at, Date.parse(alert.cleared_at))}`
    : `for ${formatAge(alert.activated_at, now)}`;
}

const crossed: Record<string, string> = {
  gt: "went above",
  gte: "reached",
  lt: "went below",
  lte: "fell to",
  eq: "became",
};
const held: Record<string, string> = {
  gt: "stayed above",
  gte: "stayed at or above",
  lt: "stayed below",
  lte: "stayed at or below",
  eq: "stayed at",
};
const withUnit = (value: number, unit: string | null, precision?: number) =>
  `${formatNumber(value, precision)}${unit ? ` ${unit}` : ""}`;

/**
 * What raised an automation alert, in a sentence: "Flow rate went above 10 L/min." It says
 * what crossed which limit, which the execution's definition knows; the reading's value at
 * that moment is not kept. Null when there is nothing to say beyond the automation's name.
 */
export function triggerSentence(trigger: AlertTrigger | null | undefined): string | null {
  const reading = trigger?.readings[0];
  if (!trigger || !reading) return null;
  const name = reading.name ?? "The reading";
  const condition = trigger.condition;
  if (!condition) {
    const names = trigger.readings.map((item) => item.name).filter(Boolean);
    if (!names.length) return null;
    return `This automation watches ${
      names.length > 1 ? `${names.slice(0, -1).join(", ")} and ${names.at(-1)}` : names[0]
    }.`;
  }
  if (condition.kind === "hysteresis")
    return `${name} went above ${withUnit(condition.activate_above, reading.unit)}. It clears below ${withUnit(condition.clear_below, reading.unit)}.`;
  const limit = withUnit(condition.value, reading.unit);
  return trigger.sustained_seconds
    ? `${name} ${held[condition.operator] ?? "met"} ${limit} for ${formatDuration(trigger.sustained_seconds)}.`
    : `${name} ${crossed[condition.operator] ?? "met"} ${limit}.`;
}

/** The limit to draw across the reading's chart, when one number is the limit. */
export function triggerLimit(trigger: AlertTrigger | null | undefined): number | null {
  const condition = trigger?.condition;
  if (!condition) return null;
  return condition.kind === "hysteresis" ? condition.activate_above : condition.value;
}

export type AlertCondition = "active" | "cleared" | "all";
/** The list shows active alerts unless the URL asks for cleared or all. */
export function conditionOf(params: URLSearchParams): AlertCondition {
  const value = params.get("condition");
  return value === "cleared" || value === "all" ? value : "active";
}

/** What the phone list shows (spec 056): your own active ones, all active ones, cleared ones, or active and cleared. */
export type AlertsView = "mine" | AlertCondition;
/** Address keys that narrow the list. */
export const alertFilterKeys = ["search", "acknowledged", "kind", "device", "entity", "workflow", "assignee", "muted", "view"];
/**
 * The view an address names, or null when it names none and the page chooses: **For you** when
 * that has an active alert, otherwise **All active**. A filter without a view means all active.
 */
export function viewOf(params: URLSearchParams): AlertsView | null {
  if (params.get("for") === "me") return "mine";
  if (params.has("condition")) return conditionOf(params);
  return alertFilterKeys.some((key) => params.has(key)) ? "active" : null;
}
/** The address keys that name a view. */
export const viewParams = (view: AlertsView) => ({ for: view === "mine" ? "me" : null, condition: view === "mine" ? null : view });
/** The page URL as it reads once its view is known. */
export function withView(params: URLSearchParams, view: AlertsView) {
  const next = new URLSearchParams(params);
  for (const [key, value] of Object.entries(viewParams(view)))
    if (value) next.set(key, value);
    else next.delete(key);
  return next;
}

/**
 * Whether this person may acknowledge the alert, which nobody has yet: they manage devices, or
 * it told them (spec 053). The API says which; one from before it did means managing alone.
 */
export const mayAcknowledge = (
  alert: Pick<Alert, "acknowledged_at"> & Partial<Pick<Alert, "may_acknowledge">>,
  capabilities: { manage: boolean },
) => !alert.acknowledged_at && (alert.may_acknowledge ?? capabilities.manage);

/** One row of a list: a source with its latest alert, or one alert. */
export type AlertRow = { key: string; alert: Alert; source: AlertSource | null };
/** How many alerts of a row nobody has acknowledged. */
export const waiting = (row: AlertRow) => (row.source ? row.source.unacknowledged : Number(!row.alert.acknowledged_at));
/**
 * Whether this person may acknowledge what a row stands for. Without managing devices that is an
 * alert that told them, and a source of several only in their own list (`mine`): any other can
 * hold some that did not.
 */
export const mayAcknowledgeRow = (row: AlertRow, capabilities: { manage: boolean }, mine = false) =>
  waiting(row) > 0 &&
  (capabilities.manage ||
    (mayAcknowledge({ ...row.alert, acknowledged_at: null }, capabilities) && (mine || !row.source || row.source.occurrences === 1)));

/** A reading as a row says it: "8.4 °C", "On"; null when it is no value to show. */
export function readingText(reading: ReadingNow | null, watched: { unit: string | null; precision: number | null }) {
  if (!reading || reading.value === null || reading.source_bad || reading.quality === "invalid") return null;
  if (typeof reading.value === "boolean") return reading.value ? "On" : "Off";
  return typeof reading.value === "number"
    ? withUnit(reading.value, watched.unit, watched.precision ?? undefined)
    : reading.value;
}
/** The limit of a watched reading: "limit 5.0 °C". */
export function limitText({ limit, unit, precision }: Pick<NonNullable<AlertReading["watched"]>, "limit" | "unit" | "precision">) {
  if (!limit) return null;
  const value = limit.kind === "hysteresis" ? limit.activate_above : limit.value;
  // Never rounded to another number: a limit of 5.25 stays that on a reading shown with one decimal.
  const exact = precision !== null && Number(value.toFixed(precision)) === value ? precision : undefined;
  return `limit ${withUnit(value, unit, exact)}`;
}

/** What a connectivity alert found, in a sentence or two. `at` says a time. */
export function offlineText(alert: ConnectivityAlert, at: (iso: string) => string) {
  if (alert.kind === "override_unreleased")
    return "Still out of automatic: its override was due to end, and the release did not arrive.";
  const heard = alert.last_seen_at ? `Nothing heard since ${at(alert.last_seen_at)}.` : "It was never heard from.";
  const behind = alert.kind === "device_offline" ? 0 : alert.devices_total;
  return behind ? `${heard} ${behind.toLocaleString()} ${behind === 1 ? "device" : "devices"} went quiet with it.` : heard;
}

/** The heading over a day's rows: "Today", "Yesterday", "30 Dec". */
export function dayOf(iso: string, now = Date.now()) {
  const date = new Date(iso);
  const day = (offset: number) => {
    const other = new Date(now);
    other.setDate(other.getDate() - offset);
    return other.toDateString();
  };
  if (date.toDateString() === day(0)) return "Today";
  if (date.toDateString() === day(1)) return "Yesterday";
  return date.toLocaleDateString(undefined, {
    month: "short",
    day: "numeric",
    ...(date.getFullYear() !== new Date(now).getFullYear() && { year: "numeric" }),
  });
}
/** Rows in runs of one day, in the order they come. */
export function byDay<T>(rows: T[], at: (row: T) => string, now = Date.now()) {
  const days: { title: string; rows: T[] }[] = [];
  for (const row of rows) {
    const title = dayOf(at(row), now);
    if (days.at(-1)?.title === title) days.at(-1)!.rows.push(row);
    else days.push({ title, rows: [row] });
  }
  return days;
}

/** Alerts API filters for the page URL: the condition default applied and "assignee=me" resolved to the signed-in user. */
export function alertQuery(params: URLSearchParams, me?: number) {
  const query = new URLSearchParams(params);
  query.delete("view");
  if (params.get("for") !== "me") query.delete("for");
  const condition = conditionOf(params);
  if (condition === "all") query.delete("condition");
  else query.set("condition", condition);
  query.delete("assignee");
  if (params.get("assignee") === "me" && me !== undefined) query.set("assignee", String(me));
  // The page keeps entity=…; the API filters by the place's coverage as entity_uuid (spec 009).
  const entity = query.get("entity");
  query.delete("entity");
  if (entity) query.set("entity_uuid", entity);
  // The page keeps kind=…&kind=…; the API takes a repeated kind[].
  query.delete("kind");
  for (const kind of kindsOf(params)) query.append("kind[]", kind);
  return query;
}

/** The kinds in the page URL, known values only. */
export const kindsOf = (params: URLSearchParams) =>
  params.getAll("kind").filter((kind): kind is AlertKind => alertKinds.includes(kind as AlertKind));

/**
 * One key per source, as grouped by the alerts API: a workflow and its device, or a
 * connectivity kind and its subject.
 */
export function sourceKey(item: Alert | AlertSource): string {
  const alert = "latest" in item ? item.latest : item;
  return alert.kind === "workflow"
    ? `${alert.workflow_uuid}|${alert.device_uuid}`
    : `${alert.kind}|${alert.subject.type}:${subjectId(alert.subject)}`;
}

/**
 * The alerts filters that find every occurrence of a connectivity alert's source. The API
 * filters by device, so a gateway or connection alert is found through a device it lists;
 * callers keep the alerts whose subject matches (`sameSubject`).
 */
export function subjectQuery(alert: Pick<Alert, "kind" | "device_uuid" | "devices">) {
  const device = alert.device_uuid ?? alert.devices[0]?.uuid;
  const query = new URLSearchParams();
  query.append("kind[]", alert.kind);
  if (device) query.set("device", device);
  return query;
}
export const sameSubject = (alert: Alert, other: Alert) =>
  alert.kind === other.kind &&
  (alert.kind === "workflow" || other.kind === "workflow"
    ? alert.workflow_uuid === other.workflow_uuid && alert.device_uuid === other.device_uuid
    : subjectId(alert.subject) === subjectId(other.subject) && alert.subject.type === other.subject.type);

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
/** Alert ids are UUIDs; any other path segment cannot name an alert, so there is nothing to ask the API. */
export const isAlertId = (value: string) => UUID.test(value);

/** Event log vocabulary matches alerts: an event needs attention while Active, otherwise it is Cleared. */
export function eventState(event: Pick<NotificationEvent, "status" | "active">) {
  return event.status === "firing" && event.active ? "Active" : "Cleared";
}

/** Event types in the log. Device offline alerts are events too, though they have no email grid of their own. */
export const eventSources: Record<NotificationEventSource, string> = {
  workflow: "Workflow alerts",
  connectivity: "Device offline",
  service: "Service monitoring",
  watchdog: "Host watchdog",
};
/** A source this portal does not know yet still gets a name, so one new event type cannot break the log. */
export const eventSourceLabel = (source: string) => (eventSources as Record<string, string>)[source] ?? humanize(source);

/**
 * Notification center links used tab=preferences and status=resolved. Preferences now live in
 * Settings → My notifications; everything else carries its filters into the event log.
 */
export function legacyNotificationPath(org: string, params: URLSearchParams) {
  if (params.get("tab") === "preferences") return `/organizations/${encodeURIComponent(org)}/settings/my-notifications`;
  const query = new URLSearchParams(params);
  query.delete("tab");
  if (query.get("status") === "resolved") query.set("status", "cleared");
  return `/organizations/${encodeURIComponent(org)}/alerts/events${query.size ? `?${query}` : ""}`;
}
