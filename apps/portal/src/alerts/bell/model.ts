import type { AlertKind, AlertNotification, AlertNotificationSummary } from "@iot-os/api-client";

export const alertBellKeys = {
  summary: (org: string) => ["alert-notification-summary", org] as const,
  list: (org: string) => ["alert-notifications", org] as const,
};

/** Polling: every 15 s while the tab is visible, every 60 s while hidden (spec 022, FR-009). */
export const pollInterval = (visibility: DocumentVisibilityState) => (visibility === "hidden" ? 60_000 : 15_000);

/**
 * `baseline` is the newest activation this page has accounted for: the backlog at the
 * first summary, then each one it chimed for. Ids are UUIDv7, so they compare as text.
 */
export type ChimeState = { started: boolean; baseline: string | null };

export const initialChime: ChimeState = { started: false, baseline: null };

/**
 * Whether a summary brings a new unread activation. The first summary only sets the
 * baseline, so the backlog never chimes; several new ones between checks chime once.
 */
export function nextChime(
  state: ChimeState,
  summary: Pick<AlertNotificationSummary, "newest_unread_activation_id">,
): { state: ChimeState; chime: string | null } {
  const newest = summary.newest_unread_activation_id ?? null;
  if (!state.started) return { state: { started: true, baseline: newest }, chime: null };
  if (newest && (!state.baseline || newest > state.baseline)) return { state: { started: true, baseline: newest }, chime: newest };
  return { state, chime: null };
}

const connectivityLabels: Record<Exclude<AlertKind, "workflow">, string> = {
  device_offline: "Device offline",
  gateway_offline: "Gateway offline",
  connection_lost: "Connection lost",
  override_unreleased: "Override not released",
};

/**
 * How the bell names a notification: by its automation, or for a device connectivity
 * alert by its kind and what it is about ("Device offline · Freezer 2"). The device is
 * named separately only for automation alerts.
 */
export function notificationNames(item: Pick<AlertNotification, "kind" | "subject" | "workflow" | "device">): {
  title: string;
  device?: string;
} {
  if (item.workflow) return { title: item.workflow.name, device: item.device?.name };
  const label = item.kind === "workflow" ? "Alert" : connectivityLabels[item.kind];
  return { title: item.subject ? `${label} · ${item.subject.name}` : label };
}

/** What became of the alert an activation told of: it may have cleared, or somebody may have it. */
export function conditionNow(item: Pick<AlertNotification, "transition" | "alert">): string | undefined {
  if (item.transition !== "activated") return undefined;
  if (item.alert.condition !== "active") return "Cleared since";
  return item.alert.acknowledged_at ? "Still active, acknowledged" : "Still active";
}

/** The bell offers Acknowledge for an alert that still waits for somebody. */
export const canAcknowledge = (item: Pick<AlertNotification, "transition" | "alert">) =>
  item.transition === "activated" &&
  item.alert.condition === "active" &&
  !item.alert.acknowledged_at &&
  item.alert.may_acknowledge;
