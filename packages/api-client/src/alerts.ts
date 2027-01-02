/**
 * What raised an alert: an automation, device connectivity monitoring (spec 018), or an
 * override whose release at the end of its duration did not arrive (spec 040 FR-020).
 */
export type AlertKind = "workflow" | "device_offline" | "gateway_offline" | "connection_lost" | "override_unreleased";
export type AlertSeverity = "critical" | "warning" | "info";
export type AlertDevice = { uuid: string; name: string };
/**
 * What a device connectivity alert is about. `uuid` is null for another organization's
 * gateway that serves the alert's hosted devices (spec 031): it is named only.
 */
export type AlertSubject = { type: "device" | "gateway" | "adapter"; uuid: string | null; name: string };

/** Why a device connectivity alert opened (spec 018). */
export type ConnectivityCause = "death_certificate" | "missed_check_in" | "gateway_offline" | "source_disconnected" | "release_failed";
/** Why monitoring ended an open connectivity alert; such an alert reads as cleared. */
/** `device_moved`: the platform ended it when its device moved to another organization (spec 031). */
export type ConnectivityStopReason = "device_deactivated" | "monitoring_disabled" | "definition_removed" | "device_moved";
export type ConnectivityKind = Exclude<AlertKind, "workflow">;

/** Fields every alert has. The connectivity fields are null (false, 0) on automation alerts. */
type AlertBase = {
  uuid: string;
  /** Automation alerts are always `warning`; connectivity alerts take their device's severity. */
  severity: AlertSeverity;
  episode: number;
  /** A stopped connectivity alert is `cleared` with `stopped_reason` set. */
  condition: "active" | "cleared";
  activated_at: string | null;
  cleared_at: string | null;
  acknowledged_at: string | null;
  acknowledged_by: number | null;
  acknowledged_by_name: string | null;
  assignee: { id: number; name: string } | null;
  assigned_at: string | null;
  /** The devices the alert concerns, at most 100 by name; `devices_total` counts them all. */
  devices: AlertDevice[];
  devices_total: number;
  /** The subject device's site; for a gateway, the site all its listed devices share. */
  site: { uuid: string; name: string; timezone: string } | null;
  /** Where the device stands in the hierarchy; for a gateway or connection, the place all its devices share. */
  place: { uuid: string; name: string; path: string } | null;
  /** Whether you may acknowledge it: you manage devices, or it told you. It stays the same once acknowledged. */
  may_acknowledge: boolean;
  cause: ConnectivityCause | null;
  /** When the offline condition began (receipt time). */
  offline_since: string | null;
  /** When the platform last heard from the subject (receipt time). */
  last_seen_at: string | null;
  /** The observed time of the device's newest reading, as the device or vendor reported it. */
  last_observed_at: string | null;
  /** The Offline after in effect when the alert opened; null while it was still learning. */
  threshold_seconds: number | null;
  /** The threshold came from the reporting and poll intervals rather than a setting. */
  threshold_automatic: boolean | null;
  reporting_interval_seconds: number | null;
  poll_interval_seconds: number | null;
  grace_seconds: number | null;
  stopped_reason: ConnectivityStopReason | null;
  /** Kept aside: it opened while its subject was muted, and is left out of lists unless asked for. */
  muted: boolean;
  /** Opened while its subject was flapping, so nobody was notified. */
  held: boolean;
  held_count: number;
};
/**
 * What an automation alert watches, read from the execution that raised it. The alert keeps
 * no value: this names what was compared, never what the reading was.
 */
export type AlertTrigger = {
  /** The readings that feed the alert step, at most five. `name` is null for a device that is gone or not yours. */
  readings: { device_uuid: string; parameter_uuid: string; name: string | null; unit: string | null }[];
  /** Set only when one comparison of one unconverted reading decides the alert. */
  condition:
    | { kind: "compare"; operator: "gt" | "gte" | "lt" | "lte" | "eq"; value: number }
    | { kind: "hysteresis"; activate_above: number; clear_below: number }
    | null;
  /** How long the comparison has to hold before the alert is raised. */
  sustained_seconds: number | null;
  /** The comparison reads an aggregate over this window rather than each reading. */
  window: { aggregate: string | null; duration_seconds: number | null } | null;
};
export type WorkflowAlert = AlertBase & {
  /** Automation alerts; device connectivity alerts are the other `AlertKind`s. */
  kind: "workflow";
  /** On one alert only (GET, acknowledge, assign), never in lists; null when the execution has no steps to read. */
  trigger?: AlertTrigger | null;
  workflow_uuid: string;
  workflow_name: string;
  operation_uuid: string;
  device_uuid: string;
  /** Null when the device record is gone. */
  device_name: string | null;
  execution_stopped_reason: string | null;
  subject: null;
};
/** A device, gateway or adapter connection that went offline (spec 018). */
export type ConnectivityAlert = AlertBase & {
  kind: ConnectivityKind;
  workflow_uuid: null;
  workflow_name: null;
  operation_uuid: null;
  /** The subject device of a device alert; null for gateway and connection alerts. */
  device_uuid: string | null;
  device_name: string | null;
  execution_stopped_reason: null;
  subject: AlertSubject;
};
/** One alert episode of any kind, as GET alerts lists it. */
export type Alert = WorkflowAlert | ConnectivityAlert;
export type AlertComment = {
  uuid: string;
  body: string;
  created_by: number;
  author_name: string;
  created_at: string;
};
export type AlertDelivery = {
  uuid: string;
  recipient_id: number;
  recipient_name: string;
  type: "activated" | "cleared";
  /** Spec 033: email or push. */
  channel: "email" | "push";
  /** Push may also be `summarised`: carried by a burst summary instead (never retried). */
  status: string;
  attempts: number;
  retry_generation: number;
  /** Push only: devices tried in the latest attempt and those whose push service accepted it. */
  devices_total: number | null;
  devices_reached: number | null;
  /** Push rows have one entry per device, with its label and the push service status. */
  history: { attempt: number; status: string; created_at: string; device_label: string | null; response_status: number | null }[];
  sent_at: string | null;
  diagnostic: string | null;
};
export type AlertPage<T> = {
  data: T[];
  meta: { current_page: number; last_page: number; total: number };
};
/** GET alerts?group=source: one row per source, counted over the filtered alerts. */
type AlertSourceCounts = {
  occurrences: number;
  unacknowledged: number;
  active: number;
  first_activated_at: string | null;
  last_activated_at: string | null;
};
/** A workflow on one device. */
export type WorkflowAlertSource = AlertSourceCounts & {
  kind: "workflow";
  workflow_uuid: string;
  device_uuid: string;
  latest: WorkflowAlert;
};
/** A connectivity kind and its subject (device, gateway or adapter). */
export type ConnectivityAlertSource = AlertSourceCounts & {
  kind: ConnectivityKind;
  workflow_uuid: null;
  device_uuid: string | null;
  latest: ConnectivityAlert;
};
export type AlertSource = WorkflowAlertSource | ConnectivityAlertSource;
/** Listed alerts (all must belong to the organization), or every unacknowledged alert of one source. */
export type AlertAcknowledgement =
  | { alert_uuids: string[] }
  | {
      workflow_uuid: string;
      device_uuid: string;
      condition?: "active" | "cleared";
      assignee?: number;
    };

/** One alert transition a person received as a recipient: their bell (spec 022). Names are as they were when it arrived. */
export type AlertNotification = {
  /** UUIDv7: sorts by time, so the newest id is also a cursor. */
  id: string;
  transition: "activated" | "cleared";
  occurred_at: string;
  created_at: string;
  read_at: string | null;
  /** The alert as it is now; `may_acknowledge` says whether you may acknowledge it. */
  alert: {
    uuid: string;
    episode: number;
    condition: "active" | "cleared";
    acknowledged_at: string | null;
    may_acknowledge: boolean;
  };
  kind: AlertKind;
  /** Null for automation alerts. */
  subject: AlertSubject | null;
  /** Null for device connectivity alerts. */
  workflow: { uuid: string; name: string } | null;
  /** Null when the alert has no bound device or it was not found. */
  device: { uuid: string; name: string } | null;
};
export type AlertNotificationPage = {
  data: AlertNotification[];
  meta: { current_page: number; last_page: number; total: number; unread: number };
};
/** Polled by the bell: a newer `newest_unread_activation_id` than the last one seen is a new alert. */
export type AlertNotificationSummary = {
  unread: number;
  newest_unread_activation_id: string | null;
  /** How many of your own alerts (`for=me`) are active and nobody has acknowledged. */
  waiting: number;
};

/** What an alert watches and its value now, asked for after the list (spec 056). */
export type AlertReading = {
  alert_uuid: string;
  /** The reading nearest to the alert; null for alerts that watch none, such as offline ones. */
  watched: {
    device_uuid: string;
    parameter_uuid: string;
    /** Null for a device that is gone. */
    name: string | null;
    unit: string | null;
    /** The decimals its profile shows it with. */
    precision: number | null;
    /** Set only when one comparison of this one reading, over no window, decides the alert. */
    limit: AlertTrigger["condition"];
    sustained_seconds: number | null;
  } | null;
  /** The newest value now, never the value that raised the alert. Null without a `limit`, or when it never reported. */
  reading: import("./readings").ReadingNow | null;
};
/** Exactly one: chosen notifications, every one up to the newest shown, or every one for an alert. */
export type AlertNotificationReadInput = { ids: string[] } | { up_to: string } | { alert_uuid: string };

export type NotificationRecipient = {
  id: number;
  name: string;
  email?: string;
};
export type NotificationSettings = {
  workflow_name: string;
  workflow_kind: WorkflowKind;
  revision: number;
  enabled: boolean;
  notify_on_clear: boolean;
  recipient_ids: number[];
  recipients: NotificationRecipient[];
};

export type WorkflowDeploymentStatus =
  | "inactive"
  | "pending"
  | "applied"
  | "failed"
  | "suspended";
/**
 * A row of GET workflows/alert-limits: a value on a device parameter at which an
 * applied automation raises or clears an alert (spec 037). It is worked out from the
 * applied deployment on each request; a condition that cannot be placed exactly on the
 * reading's own value axis gives no row.
 */
export type AlertLimit = {
  workflow_uuid: string;
  workflow_name: string;
  /** A suspended automation is not checking: list its limit, never draw it. */
  state: "running" | "suspended";
  device_uuid: string;
  parameter_uuid: string;
  /** Whether crossing the value raises the alert or clears it; `clear` comes only from hysteresis. */
  role: "raise" | "clear";
  /** The side of the value on which the alert is raised (for `clear`, on which it clears). */
  operator: "gt" | "gte" | "lt" | "lte" | "eq";
  /** In the parameter's own unit. */
  value: number;
  unit: string;
  /** The window treatment before the comparison; null when the reading is compared directly. */
  aggregate: "average" | "min" | "max" | null;
  window_seconds: number | null;
  /** How long the condition must hold before the alert is raised. */
  held_seconds: number | null;
  /** True when the alert also depends on another condition. */
  combined: boolean;
};
/** Fields of GET workflows and workflows/{uuid} used for activate and disable. */
export type AutomationWorkflow = {
  uuid: string;
  name: string;
  draft_revision: number;
  deployment_generation: number;
  deployment_status: WorkflowDeploymentStatus;
  applied_deployment_uuid: string | null;
  pending_operation_uuid: string | null;
  /** Set while archived: off, read-only and left out of lists unless asked for. Older APIs omit it. */
  archived_at?: string | null;
  archived_by?: import("./archive").ArchivedBy | null;
  /** Archived because it moved: the organization it moved to (spec 031). DAG automations only. */
  moved_to?: string | null;
  /** Bound devices that moved to another organization; it can't be turned on until they are removed. DAG automations only. */
  moved_devices?: import("./deviceMoves").MovedDevice[];
};
/** What the signed-in person may do with an organization's automations (Workflow.*). */
export type AutomationCapabilities = { view: boolean; manage: boolean; activate: boolean };
/** DAG automations (schema v2) or geofence workflows (v1). */
export type WorkflowKind = "automation" | "geofence";
/** A row of GET workflows. `kind=all` lists DAG automations next to geofence workflows. */
export type WorkflowListItem = AutomationWorkflow & { kind: WorkflowKind };
export type WorkflowDeployment = {
  uuid: string;
  generation: number;
  draft_revision: number;
  target: "active" | "inactive";
  status: "pending" | "succeeded" | "failed";
  stopped_reason: string | null;
  diagnostic: string | null;
  created_at: string;
  completed_at: string | null;
};
export type WorkflowDeploymentInput = {
  /** Reuse the same UUID when retrying the same request. */
  operation_uuid: string;
  target_state: "active" | "inactive";
  draft_revision: number;
  expected_generation: number;
};

/** The mute in effect on an automation's alert: nobody is told of it, while it is still recorded (spec 047). */
export type AlertMute = {
  muted_at: string
  /** When it ends by itself; null when it lasts until somebody unmutes. */
  muted_until: string | null
  muted_by: { user_id: number; name: string | null } | null
}
