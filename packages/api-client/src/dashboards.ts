export type DashboardBand = { label: string; color: string };
export type DashboardThreshold = DashboardBand & { value: number };
export type DashboardSource = {
  device_uuid: string;
  parameter_uuid: string;
  device_name?: string;
  label: string;
  unit: string | null;
  data_type: string;
  format?: string | null;
  display_widget?: string | null;
  precision: number | null;
  color: string;
  base: DashboardBand;
  thresholds: DashboardThreshold[];
  /** State history: this panel's colour for a boolean or enum value, over the profile's tone. */
  state_colors?: DashboardStateColor[];
  /** State history on a board or a wall: the values that count as running. Absent means on, or the states the profile calls good. */
  running_values?: (string | boolean)[];
  /** State history and Stat: what states are called where the device profile does not name them. */
  state_labels?: DashboardStateLabel[];
  /** Stat: `true` writes large numbers short (12.5 kWh for 12,480 Wh). Absent means in full; `false` is never stored. */
  shorten?: boolean;
  /** Stat with `layout: "rows"`: the row it stands in, 1 to 8. */
  row?: number;
  /** Ranges come from the reading's thresholds (spec 048); `thresholds` is then empty. Absent means the panel's own. */
  follow_thresholds?: boolean;
  /** This panel's colours for ranges or states of a followed reading, over their own. */
  range_colors?: DashboardRangeColor[];
};
/** `key` is a range's key, or a state's value. */
export type DashboardRangeColor = { key: string; color: string };
export type DashboardStateColor = { value: string | boolean; color: string };
export type DashboardStateLabel = { value: string | boolean; label: string };
export type StatusWidgetSource = DashboardSource;
export type DashboardControlColumns = "auto" | 1 | 2 | 3 | 4;
/** A row of a Stat panel laid out in rows: its name, and a bar under each value against the row's largest. */
export type StatRow = { label?: string; bar?: boolean };

/** How a State history panel shows its readings, besides as timelines. */
export type StateLayout = "board" | "wall";

export type StatusWidgetConfig = {
  sources: DashboardSource[];
  workflow_uuid?: string;
  location_device_uuids?: string[];
  geofence_uuid?: string;
  show_trails?: boolean;
  show_labels?: boolean;
  trail_window?: import("./geospatial").TrailWindow;
  columns?: DashboardControlColumns;
  /** Time series: `false` hides the alert limits of running automations (spec 037). Absent means shown; `true` is never stored. */
  alert_limits?: boolean;
  /** Gauge: `false` hides the value written beside each range limit's mark. Absent means shown; `true` is never stored. */
  range_labels?: boolean;
  /** Stat: how the panel shows its values. Absent means the default, which is never stored. */
  align?: "left" | "center" | "right";
  value_size?: "auto" | "sm" | "md" | "lg" | "xl";
  unit_style?: "small" | "full" | "raised" | "name" | "hidden";
  /** Stat: the line under a value, about the dashboard's time range. */
  detail?: "range" | "change" | "average" | "none";
  color_mode?: "value" | "background" | "none";
  value_layout?: "stacked" | "side";
  /** Stat: `false` hides the trend under each value. Absent means shown; `true` is never stored. */
  trend?: boolean;
  /**
   * Stat: `rows` puts readings in the rows their `row` names; absent means tiles. State history:
   * `board` has a row for each reading and `wall` a large tile (spec 051); absent means timelines.
   */
  layout?: "cells" | "rows" | StateLayout;
  /** State history with `layout: "board"`: `fixed` keeps the order of the readings. Absent puts what is not running first. */
  order?: "fixed";
  /** State history on a board or a wall. Absent means normal. */
  text_size?: "large";
  /** Stat: a ready-made card of one device, which finds its readings by the profile's marks (spec 050). */
  preset?: "energy_meter";
  /** Stat with `layout: "rows"`: what is said of each row, the first row first. */
  rows?: StatRow[];
  /** Stat with a preset that compares groups: from how many percent off the average one is named; 0 never says so. Absent means the preset's own. */
  compare_limit?: number;
  /** Gauge scale; required for gauge panels, min < max. */
  min?: number;
  max?: number;
  /** Text panel body, plain text up to 4000 characters; rendered as text, never HTML. */
  text?: string;
  /** Device health panel devices, up to 50; device_name is set by the server. */
  devices?: { device_uuid: string; device_name?: string }[];
  /** Consumption bars: "auto" picks a size from the range. Calendar periods choose their own. */
  bucket?: ConsumptionBucket;
  /** Consumption, and State history on a board (not 12mo). The window: the dashboard range, or a calendar period in each device's time zone. */
  period?: ConsumptionPeriod;
  /** Consumption: the counters on top of each other, with their total. Side by side is the absent key. */
  stacked?: boolean;
  /** Any panel: up to 10 dashboards its footer leads to. None is the absent key. */
  dashboard_links?: string[];
};
export type ConsumptionBucket = "auto" | "15m" | "1h" | "1d" | "1w" | "1mo";
export type ConsumptionPeriod = "dashboard" | "today" | "7d" | "month" | "12mo";
export type DashboardWidget = {
  id: string;
  schema_version: 2;
  type:
    | "status"
    | "timeseries"
    | "controls"
    | "state_history"
    | "color_history"
    | "location"
    | "alerts"
    | "gauge"
    | "table"
    | "text"
    | "device_health"
    | "consumption";
  title: string;
  description: string;
  config: StatusWidgetConfig;
};
export type DashboardRange =
  | { mode: "relative"; preset: "15m" | "1h" | "6h" | "24h" | "7d" | "30d" }
  | { mode: "absolute"; from: string; to: string };
export type DashboardView = {
  range: DashboardRange;
  timezone: "browser" | "utc";
  refresh: 0 | 5 | 10 | 30 | 60;
};
export type DashboardLayout = Partial<
  Record<
    string,
    ReadonlyArray<{ i: string; x: number; y: number; w: number; h: number }>
  >
>;
/** Organization: everyone with Dashboard.view; restricted: the owner, managers and the shares listed. */
export type DashboardAccessLevel = "organization" | "restricted";
/** What the signed-in person may do with a dashboard, beyond opening it. */
export type DashboardAbilities = { edit: boolean; share: boolean; delete: boolean };
export type DashboardCapabilities = { view: boolean; create: boolean; manage: boolean };
export type DashboardShareTarget = {
  type: "role" | "user";
  id: number;
  name: string;
  /** A member's email, or a role's member count. */
  detail: string | null;
};
export type DashboardShare = DashboardShareTarget & { level: "view" | "edit" };
export type DashboardAccessSettings = {
  access: DashboardAccessLevel;
  owner: { id: number; name: string | null } | null;
  shares: DashboardShare[];
};
export type DashboardAccessInput = {
  access: DashboardAccessLevel;
  shares: Array<Pick<DashboardShare, "type" | "id" | "level">>;
};
export type Dashboard = {
  uuid: string;
  name: string;
  /** Older APIs omit access and abilities. */
  access?: DashboardAccessLevel;
  abilities?: DashboardAbilities;
  widgets: DashboardWidget[];
  layouts: DashboardLayout;
  defaults: DashboardView;
  revision: number;
  /** Up to 10 tags, 1 to 32 characters each. */
  tags: string[];
  folder: string | null;
  /** Per-user preference; toggled with starDashboard. */
  starred: boolean;
  /** Per-user; recorded by the server when the dashboard is opened. */
  last_viewed_at: string | null;
  created_by: number | null;
  created_by_name: string | null;
  updated_by_name: string | null;
  created_at: string;
  updated_at: string;
  /** Set while archived: read-only and left out of lists unless asked for. Older APIs omit it. */
  archived_at?: string | null;
  archived_by?: import("./archive").ArchivedBy | null;
  /** Devices of its panels that moved to another organization; panels mark them. Older APIs omit it. */
  moved_devices?: import("./deviceMoves").MovedDevice[];
};
/** A dashboard on a place's page in the hierarchy, as the place lists it. */
export type EntityDashboard = Pick<Dashboard, "uuid" | "name" | "folder"> & {
  access: DashboardAccessLevel;
  updated_at: string | null;
};
/** tags and folder are optional on update; omitted values keep what is stored. */
export type DashboardInput = Pick<
  Dashboard,
  "name" | "widgets" | "layouts" | "defaults"
> &
  Partial<Pick<Dashboard, "tags" | "folder">>;
export type DashboardRevisionSummary = {
  revision: number;
  name: string;
  /** Who made the version besides the person: the dashboard assistant, or an agent draft (reserved). Null for a person's save. */
  origin?: "assistant" | "agent" | null;
  widget_count: number;
  updated_by_name: string | null;
  created_at: string;
};
export type DashboardRevision = DashboardRevisionSummary &
  Pick<Dashboard, "widgets" | "layouts" | "defaults" | "tags" | "folder">;

export interface WorkflowLocationOverview {
  workflow_uuid: string;
  workflow_name: string;
  deployment_status: string;
  operation_uuid: string | null;
  snapshot: null | {
    evaluated_at: string;
    device_uuid: string;
    configuration_uuid: string;
    max_age_seconds: number;
    geometry: { type: string; coordinates: number[][][] };
    fix: null | {
      status: string;
      reason: string;
      event_id: string;
      observed_at: string | null;
      received_at: string | null;
      historical: boolean;
      live_eligible: boolean;
      timestamp_source: string;
      point: {
        latitude: number;
        longitude: number;
        accuracy_metres: number | null;
      } | null;
    };
    execution: {
      enabled: boolean;
      stopped_reason: string | null;
      updated_at: string;
      consumer_healthy: boolean;
      state: {
        last_event_id: string;
        condition: string;
        active: boolean;
        expires_at: string | null;
        evaluated_at: string;
      };
    };
  };
}
export interface WorkflowAlertOverview {
  workflow_uuid: string;
  workflow_name: string;
  checked_at: string;
  active: number;
  unacknowledged_active: number;
  total: number;
  recent: {
    uuid: string;
    episode: number;
    activated_at: string;
    cleared_at: string | null;
    acknowledged_at: string | null;
  }[];
}
