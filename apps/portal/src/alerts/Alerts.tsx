import { useMemo, useRef, useState } from "react";
import {
  keepPreviousData,
  useMutation,
  useQueries,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { Navigate, Route, Routes, useNavigate, useParams } from "react-router-dom";
import type { Alert as AlertItem, AlertSource } from "@iot-os/api-client";
import { Button } from "@iot-os/ui/components/button";
import { Checkbox } from "@iot-os/ui/components/checkbox";
import {
  DataTable,
  RefLink,
  RowLink,
  ToolbarButton,
  type DataColumn,
  type DataGroup,
} from "@iot-os/ui/components/data-table";
import { EmptyState } from "@iot-os/ui/components/empty-state";
import { Field, FieldLabel } from "@iot-os/ui/components/field";
import { RelativeTime } from "@iot-os/ui/components/freshness";
import { RecordSheet } from "@iot-os/ui/components/record-sheet";
import { SearchableSelect } from "@iot-os/ui/components/searchable-select";
import {
  SegmentedControl,
  SegmentedControlItem,
} from "@iot-os/ui/components/segmented-control";
import { SummaryTiles } from "@iot-os/ui/components/summary-tiles";
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile";
import { useUrlState } from "@iot-os/ui/hooks/use-url-state";
import { formatAge, formatDateTime } from "@iot-os/ui/lib/format";
import { BellIcon, BookOpenIcon, SparklesIcon } from "lucide-react";
import { toast } from "sonner";
import { usePageContext } from "../assistant/pageContext";
import { Confirm, RequestError } from "../components/forms";
import { ActiveMutes } from "../connectivity/Mutes";
import { DeviceEmpty, devicePath, useDeviceOrganization } from "../devices/shared";
import { EntityPicker } from "../hierarchy/EntityPicker";
import { hierarchyPath } from "../hierarchy/shared";
import { api } from "../lib/api";
import { usePanel } from "../panel/context";
import { AlertDetail, type CommentDraft } from "./AlertDetail";
import { EventLogPage } from "./EventLog";
import { Inbox } from "./Inbox";
import {
  alertCause,
  alertKinds,
  alertQuery,
  alertTitle,
  conditionOf,
  isAlertId,
  kindLabel,
  kindsOf,
  sourceKey,
} from "./model";
import { acknowledgeListed, clock, conditionMark, plural, subjectAlerts, subjectPath } from "./shared";

export default function AlertRoutes() {
  return (
    <Routes>
      <Route index element={<AlertsPage />} />
      <Route path="events" element={<EventLogPage />} />
      <Route path="preferences" element={<MovedToSettings section="email" />} />
      <Route path="notifications" element={<MovedToSettings section="notifications" />} />
      <Route path="notifications/:workflowUuid" element={<MovedToSettings section="notifications" />} />
      {/* A guessed alerts/settings link would otherwise be read as an alert id. */}
      <Route path="settings" element={<MovedToSettings section="notifications" />} />
      <Route path=":alertUuid" element={<AlertsPage />} />
    </Routes>
  );
}

/** Notification settings and email preferences moved to Settings; old links keep working. */
function MovedToSettings({ section }: { section: "notifications" | "email" }) {
  const { org } = useDeviceOrganization();
  const { workflowUuid } = useParams();
  const rest = workflowUuid ? `/${encodeURIComponent(workflowUuid)}` : "";
  return <Navigate replace to={`/organizations/${org}/settings/${section}${rest}`} />;
}

/** One row of the list: a source with its latest alert, or one alert. */
type Row = { key: string; alert: AlertItem; source: AlertSource | null };

const conditions = [
  { value: "active", label: "Active" },
  { value: "cleared", label: "Cleared" },
  { value: "all", label: "All" },
] as const;
const acknowledgements = [
  { value: "0", label: "Unacknowledged" },
  { value: "1", label: "Acknowledged" },
];
/** Address keys that narrow the list; the condition has tabs of its own and stays. */
const filterKeys = ["search", "acknowledged", "kind", "device", "entity", "workflow", "assignee", "muted", "view"];

/** The automation, or the kind of a connectivity alert: the device has a column of its own. */
const headline = (alert: AlertItem) =>
  alert.kind === "workflow" ? alert.workflow_name : kindLabel(alert.kind);
const deviceName = (alert: AlertItem) =>
  alert.kind === "workflow" ? alert.device_name : alert.subject.name;
const placeName = (alert: AlertItem) => alert.place?.path ?? alert.site?.name;
const waiting = (row: Row) =>
  row.source ? row.source.unacknowledged : Number(!row.alert.acknowledged_at);
/** How long it has been active, or was until it cleared. */
const lasted = (alert: AlertItem) =>
  alert.activated_at
    ? formatAge(alert.activated_at, alert.cleared_at ? Date.parse(alert.cleared_at) : undefined)
    : null;

function acknowledgement(row: Row) {
  const open = waiting(row);
  if (!open) return "Acknowledged";
  return row.source && row.source.occurrences > 1 ? `${open.toLocaleString()} unacknowledged` : "Unacknowledged";
}

/** Amber while an active alert waits for someone; a cleared one waits quietly. */
function Acknowledgement({ row }: { row: Row }) {
  const { alert } = row;
  if (waiting(row))
    return <span className={alert.cleared_at ? undefined : "text-warning"}>{acknowledgement(row)}</span>;
  return (
    <span
      className="text-muted-foreground"
      title={
        alert.acknowledged_at
          ? `By ${alert.acknowledged_by_name ?? "a former member"}, ${formatDateTime(alert.acknowledged_at)}`
          : undefined
      }
    >
      Acknowledged
    </span>
  );
}

/** Says how many alerts of a group nobody has acknowledged. */
const groupNote = (rows: Row[]) => {
  const open = rows.reduce((total, row) => total + waiting(row), 0);
  return open ? (
    <span className="text-warning">{open.toLocaleString()} unacknowledged</span>
  ) : (
    <span className="text-muted-foreground">all acknowledged</span>
  );
};

/**
 * Every alert as a table. Repeats of one source (a workflow on a device, or one thing that
 * went offline) share a row unless the address asks for individual alerts. An alert opens
 * in a sheet over the list; on phones it has a page of its own.
 */
function AlertsPage() {
  const { alertUuid: selected } = useParams();
  const navigate = useNavigate();
  const phone = useIsMobile();
  const { org, capabilities, query: organization } = useDeviceOrganization();
  const { openPanel } = usePanel();
  const cache = useQueryClient();
  const url = useUrlState();
  const { params } = url;
  const list = `/organizations/${org}/alerts`;
  const search = params.size ? `?${params}` : "";
  // On phones the open alert replaces the list.
  const page = Boolean(selected) && phone;
  const listed = capabilities.view && !page;
  const grouped = params.get("view") !== "individual";
  const condition = conditionOf(params);
  const mine = params.get("assignee") === "me";
  const muted = params.get("muted") === "1";
  const session = useQuery({
    queryKey: ["session"],
    queryFn: () => api.me(),
    staleTime: Infinity,
    enabled: mine,
  });
  const ready = listed && (!mine || Boolean(session.data));
  // The URL keeps "assignee=me" and leaves the default condition out; the API gets ids and explicit filters.
  const server = alertQuery(params, session.data?.id);
  const sources = useQuery({
    queryKey: ["alerts", org, "sources", server.toString()],
    queryFn: () => api.alertSources(org, server.toString()),
    enabled: ready && grouped,
    refetchInterval: 5000,
    placeholderData: keepPreviousData,
  });
  const individual = useQuery({
    queryKey: ["alerts", org, "list", server.toString()],
    queryFn: () => api.alerts(org, server.toString()),
    enabled: ready && !grouped,
    refetchInterval: 5000,
    placeholderData: keepPreviousData,
  });
  const query = grouped ? sources : individual;
  const countBase = new URLSearchParams(server);
  for (const key of ["condition", "page", "sort"]) countBase.delete(key);
  countBase.set("per_page", "1");
  // The figures over the list count every alert, whatever the filters.
  const figures = [
    { label: "Active now", hint: "Conditions currently true", tone: "warning", query: "condition=active", search: "" },
    { label: "Active, unacknowledged", hint: "Nobody has confirmed seeing these", tone: "critical", query: "condition=active&acknowledged=0", search: "?acknowledged=0" },
    { label: "Cleared, unacknowledged", hint: "History waiting for review", tone: undefined, query: "condition=cleared&acknowledged=0", search: "?condition=cleared&acknowledged=0" },
  ] as const;
  const counts = useQueries({
    queries: [
      ...conditions.map(({ value }) => {
        const count = new URLSearchParams(countBase);
        if (value !== "all") count.set("condition", value);
        return count.toString();
      }),
      ...figures.map((figure) => `${figure.query}&per_page=1`),
    ].map((count) => ({
      queryKey: ["alerts", org, "count", count],
      queryFn: () => api.alerts(org, count),
      enabled: ready,
      refetchInterval: 10000,
      placeholderData: keepPreviousData,
    })),
  });
  // Shares the detail's cache entry, so the row of an older occurrence stays marked.
  const selectedAlert = useQuery({
    queryKey: ["alert", org, selected],
    queryFn: () => api.alert(org, selected!),
    enabled: capabilities.view && Boolean(selected) && isAlertId(selected!),
  });
  const open = selected && selectedAlert.data?.uuid === selected ? selectedAlert.data : null;

  const device = params.get("device");
  const entity = params.get("entity");
  const workflow = params.get("workflow");
  const kinds = kindsOf(params);
  const acknowledged = params.get("acknowledged");
  const text = params.get("search") ?? "";
  const [deviceSearch, setDeviceSearch] = useState("");
  const [devicePage, setDevicePage] = useState(1);
  const devices = useQuery({
    queryKey: ["alert-device-options", org, deviceSearch, devicePage],
    queryFn: () => api.devices(org, { search: deviceSearch, page: devicePage }),
    enabled: listed,
  });
  const placeEntity = useQuery({
    queryKey: ["entity", org, entity],
    queryFn: () => api.entity(org, entity!),
    enabled: listed && Boolean(entity),
  });
  const [workflowSearch, setWorkflowSearch] = useState("");
  const [workflowPage, setWorkflowPage] = useState(1);
  const workflows = useQuery({
    queryKey: ["alert-workflow-options", org, workflowSearch, workflowPage],
    queryFn: () => api.dashboardWorkflows(org, workflowSearch, workflowPage, "all"),
    enabled: listed,
  });

  const rows = useMemo<Row[] | undefined>(
    () =>
      grouped
        ? sources.data?.data.map((source) => ({ key: sourceKey(source), alert: source.latest, source }))
        : individual.data?.data.map((alert) => ({ key: alert.uuid, alert, source: null })),
    [grouped, sources.data, individual.data],
  );
  // Selection belongs to one list: changing filters, page or grouping starts over.
  const listKey = `${grouped}:${server}`;
  const [picked, setPicked] = useState({ key: "", ids: [] as string[] });
  const chosen = (rows ?? []).filter((row) => picked.key === listKey && picked.ids.includes(row.key) && waiting(row) > 0);
  const pending = chosen.reduce((total, row) => total + waiting(row), 0);
  const [confirm, setConfirm] = useState(false);
  const acknowledge = useMutation({
    mutationFn: async () => {
      if (!grouped)
        return (await api.acknowledgeAlerts(org, { alert_uuids: chosen.map((row) => row.key) }))
          .acknowledged;
      // Each source acknowledges what the list counted: the same condition and assignee filters.
      const assignee = server.get("assignee");
      let total = 0;
      for (const { source } of chosen) {
        if (!source) continue;
        if (source.kind === "workflow") {
          total += (
            await api.acknowledgeAlerts(org, {
              workflow_uuid: source.workflow_uuid,
              device_uuid: source.device_uuid,
              ...(condition !== "all" && { condition }),
              ...(assignee && { assignee: Number(assignee) }),
            })
          ).acknowledged;
          continue;
        }
        // Connectivity sources have no workflow: acknowledge their alerts by id.
        const items = await subjectAlerts(org, source.latest, {
          acknowledged: "0",
          ...(condition !== "all" && { condition }),
          ...(assignee && { assignee }),
        });
        total += await acknowledgeListed(org, items.map((item) => item.uuid));
      }
      return total;
    },
    onSuccess: (total) => {
      setPicked({ key: "", ids: [] });
      toast.success(`Acknowledged ${plural(total, "alert")}.`);
    },
    onSettled: () => {
      void cache.invalidateQueries({ queryKey: ["alerts", org] });
      void cache.invalidateQueries({ queryKey: ["alert", org] });
    },
  });

  const find = (named: (alert: AlertItem) => boolean) => (rows ?? []).find((row) => named(row.alert))?.alert;
  const filteredDevice =
    devices.data?.data.find((item) => item.uuid === device)?.name ?? find((alert) => alert.device_uuid === device)?.device_name ?? undefined;
  const filteredWorkflow =
    workflows.data?.data.find((item) => item.uuid === workflow)?.name ?? find((alert) => alert.workflow_uuid === workflow)?.workflow_name ?? undefined;

  usePageContext({
    item: open ? { kind: "alert", uuid: open.uuid, name: alertTitle(open) } : null,
    // A ticked source stands for its latest alert.
    selected: chosen.map(({ alert }) => ({ kind: "alert" as const, uuid: alert.uuid, name: alertTitle(alert) })),
    filters: page
      ? {}
      : {
          Condition: conditions.find((item) => item.value === condition)!.label,
          ...(acknowledged === "0" && { Acknowledged: "Unacknowledged only" }),
          ...(acknowledged === "1" && { Acknowledged: "Acknowledged only" }),
          ...(mine && { Assignee: "Me" }),
          ...(muted && { Muted: "Only alerts that opened while muted" }),
          ...(text && { Search: text }),
          ...(device && filteredDevice && { Device: filteredDevice }),
          ...(entity && placeEntity.data && { Place: placeEntity.data.path }),
          ...(workflow && filteredWorkflow && { Automation: filteredWorkflow }),
          ...(kinds.length > 0 && { Kind: kinds.map(kindLabel).join(", ") }),
        },
  });

  const columns = useMemo<DataColumn<Row>[]>(
    () => [
      {
        id: "alert",
        header: "Alert",
        mobile: "title",
        className: "max-w-80",
        value: ({ alert }) => headline(alert),
        cell: ({ alert }) => {
          // Only what the other columns do not say: why it went offline, or that its execution stopped.
          // A phone card has no columns, so its title names the device too.
          const name = phone ? alertTitle(alert) : headline(alert);
          const more = [alertCause(alert), alert.execution_stopped_reason && "Execution stopped"].filter(Boolean).join(" · ");
          return (
            <span className="flex min-w-0 items-baseline gap-2 max-md:flex-wrap max-md:gap-y-0">
              <RowLink
                to={`${list}/${alert.uuid}${search}`}
                aria-label={alertTitle(alert)}
                title={name}
                className="truncate max-md:line-clamp-3 max-md:whitespace-normal"
              >
                {name}
              </RowLink>
              {more && <span className="truncate text-meta text-muted-foreground">{more}</span>}
            </span>
          );
        },
      },
      {
        id: "device",
        header: "Device",
        mobile: "hidden",
        className: "max-w-56 truncate",
        value: ({ alert }) => deviceName(alert) ?? "Not found",
        cell: ({ alert }) => {
          const name = deviceName(alert);
          const to = alert.kind === "workflow" ? devicePath(org, alert.device_uuid) : subjectPath(org, alert.subject);
          if (!name) return <span className="text-muted-foreground">Not found</span>;
          return to ? (
            <RefLink to={to} title={name}>
              {name}
            </RefLink>
          ) : (
            <span title={name} className="text-muted-foreground">{name}</span>
          );
        },
      },
      {
        id: "place",
        header: "Place",
        className: "max-w-56 truncate text-muted-foreground",
        value: ({ alert }) => placeName(alert),
        cell: ({ alert }) =>
          alert.place ? (
            <RefLink to={hierarchyPath(org, alert.place.uuid)} title={alert.place.path}>
              {alert.place.path}
            </RefLink>
          ) : (
            <span title={alert.site?.name}>{alert.site?.name ?? "Not placed"}</span>
          ),
      },
      {
        // An offline alert's title is its kind; Group by and Filters offer it for the rest.
        id: "kind",
        header: "Kind",
        hidden: true,
        mobile: "hidden",
        className: "whitespace-nowrap text-muted-foreground",
        value: ({ alert }) => kindLabel(alert.kind),
        cell: ({ alert }) => kindLabel(alert.kind),
      },
      {
        id: "state",
        header: "State",
        mobile: "badge",
        value: ({ alert }) => alert.condition,
        cell: (row) => (
          <span className="flex flex-wrap items-center gap-x-3">
            {conditionMark(row.alert)}
            {phone && <Acknowledgement row={row} />}
          </span>
        ),
      },
      {
        id: "duration",
        header: "Duration",
        align: "end",
        className: "whitespace-nowrap tabular-nums",
        value: ({ alert }) => lasted(alert),
        cell: ({ alert }) => lasted(alert) ?? "—",
      },
      {
        id: "acknowledgement",
        header: "Acknowledgement",
        mobile: "hidden",
        className: "whitespace-nowrap",
        value: (row) => acknowledgement(row),
        cell: (row) => <Acknowledgement row={row} />,
      },
      {
        id: "assignee",
        header: "Assignee",
        className: "max-w-40 truncate",
        value: ({ alert }) => alert.assignee?.name,
        cell: ({ alert }) => alert.assignee?.name ?? <span className="text-muted-foreground">Unassigned</span>,
      },
      grouped
        ? {
            id: "repeats",
            header: "Repeats",
            align: "end",
            className: "whitespace-nowrap tabular-nums",
            // A single alert has not repeated: phones leave the line out.
            value: ({ source }) => (source && source.occurrences > 1 ? source.occurrences : null),
            cell: ({ source }) =>
              source && (
                <>
                  {source.occurrences.toLocaleString()}
                  {source.occurrences > 1 && source.first_activated_at && (
                    <span className="text-muted-foreground"> in {formatAge(source.first_activated_at)}</span>
                  )}
                </>
              ),
          }
        : {
            id: "occurrence",
            header: "Occurrence",
            align: "end",
            className: "tabular-nums",
            value: ({ alert }) => alert.episode,
            cell: ({ alert }) => alert.episode.toLocaleString(),
          },
      ...(condition === "active"
        ? []
        : [
            {
              id: "cleared",
              header: "Cleared",
              className: "whitespace-nowrap text-muted-foreground",
              value: ({ alert }) => alert.cleared_at,
              cell: ({ alert }) => (alert.cleared_at ? <RelativeTime at={alert.cleared_at} never={null} /> : "—"),
            } satisfies DataColumn<Row>,
          ]),
      {
        id: "activated",
        header: "Activated",
        sortable: true,
        align: "end",
        mobile: "hidden",
        className: "whitespace-nowrap text-muted-foreground tabular-nums",
        value: ({ alert }) => alert.activated_at,
        cell: ({ alert }) =>
          alert.activated_at ? (
            <time dateTime={alert.activated_at} title={formatDateTime(alert.activated_at)}>
              {clock(alert.activated_at)}
            </time>
          ) : (
            "Not recorded"
          ),
      },
    ],
    [org, list, search, grouped, condition, phone],
  );
  const groups = useMemo<DataGroup<Row>[]>(
    () => [
      { id: "kind", label: "Kind", value: ({ alert }) => kindLabel(alert.kind), note: groupNote },
      { id: "device", label: "Device", value: ({ alert }) => deviceName(alert), note: groupNote },
      { id: "place", label: "Place", value: ({ alert }) => placeName(alert), note: groupNote },
      { id: "acknowledgement", label: "Acknowledgement", value: (row) => (waiting(row) ? "Unacknowledged" : "Acknowledged") },
      { id: "assignee", label: "Assignee", value: ({ alert }) => alert.assignee?.name, note: groupNote },
    ],
    [],
  );

  const denied = !organization.isPending && !capabilities.view;
  const pageNumber = Number(params.get("page")) || 1;
  const pageSize = Number(params.get("per_page")) || 25;
  const total = query.data?.meta.total ?? 0;
  const alerts = counts[conditions.findIndex((item) => item.value === condition)].data?.meta.total;

  // The sheet keeps its alert while it slides out.
  const last = useRef(selected);
  if (selected) last.current = selected;
  const shown = selected ?? last.current;
  // In the order the table draws them, which Group by changes.
  const [order, setOrder] = useState<string[]>([]);
  // The address names the row at once, so quick steps are not lost while an alert loads; an
  // older occurrence is found by its source once it has.
  const openRow =
    rows?.find((row) => row.alert.uuid === selected) ??
    (open && grouped ? rows?.find((row) => row.key === sourceKey(open)) : undefined);
  const at = openRow ? order.indexOf(openRow.key) : -1;
  const step = (offset: number) => {
    const next = at < 0 ? undefined : rows?.find((row) => row.key === order[at + offset]);
    return next && (() => navigate(`${list}/${next.alert.uuid}${search}`, { replace: true }));
  };
  const [draft, setDraft] = useState<CommentDraft | null>(null);
  // Leaving the alert asked before discarding the comment, so it is not kept for the next visit.
  if (draft && draft.alert !== selected) setDraft(null);
  const detail = shown && (
    <AlertDetail
      key={`${org}:${shown}`}
      id={shown}
      search={search}
      back={phone ? list + search : undefined}
      draft={draft}
      onDraft={setDraft}
    />
  );

  const empty =
    condition === "active"
      ? ["No active alerts", "Nothing needs attention right now. Cleared alerts stay under Cleared."]
      : condition === "cleared"
        ? ["No cleared alerts", "Alerts appear here once their condition clears."]
        : ["No alerts yet", "Alerts appear when an active workflow's condition changes or a device goes offline."];
  const error = organization.error ?? query.error;

  if (page && !denied) return detail;
  return (
    <Inbox tab="alerts">
      {denied ? (
        <div className="p-4 md:p-(--page-gutter)">
          <DeviceEmpty
            title="Alerts unavailable"
            description="You need device viewing access in this organization."
          />
        </div>
      ) : (
        <div className="flex min-w-0 flex-col gap-3 p-4 md:p-(--page-gutter)">
          <SummaryTiles
            label="Summary"
            tiles={figures.map((figure, index) => ({
              label: figure.label,
              hint: figure.hint,
              tone: figure.tone,
              value: counts[conditions.length + index].data?.meta.total,
              to: list + figure.search,
              current: search === figure.search,
            }))}
          />
          <ActiveMutes org={org} canManage={capabilities.manage} />
          {!confirm && <RequestError error={acknowledge.error} />}
          <DataTable
            id="alerts"
            label="Alerts"
            noun={grouped ? ["source", "sources"] : ["alert", "alerts"]}
            rows={rows}
            rowKey={(row) => row.key}
            rowLabel={({ alert }) => (grouped ? alertTitle(alert) : `${alertTitle(alert)}, occurrence ${alert.episode}`)}
            rowHref={({ alert }) => `${list}/${alert.uuid}${search}`}
            current={selected ? openRow?.key : undefined}
            onOrder={setOrder}
            columns={columns}
            groups={groups}
            error={error ? <RequestError error={error} /> : undefined}
            views={{
              label: "Condition",
              value: condition,
              options: conditions.map((item, index) => ({ ...item, count: counts[index].data?.meta.total })),
              onChange: (value) => url.set({ condition: value === "active" ? null : value }),
            }}
            search={{
              label: "Search alerts",
              placeholder: "Search alerts, devices or places…",
              value: text,
              onChange: (value) => url.set({ search: value }),
            }}
            filters={[
              {
                id: "acknowledged",
                label: "Acknowledgement",
                anyLabel: "Any",
                options: acknowledgements,
                value: acknowledged === "0" || acknowledged === "1" ? [acknowledged] : [],
                onChange: (value) => url.set({ acknowledged: value[0] }),
              },
              {
                id: "kind",
                label: "Kind",
                anyLabel: "All kinds",
                multiple: true,
                options: alertKinds.map((kind) => ({ value: kind, label: kindLabel(kind) })),
                value: kinds,
                onChange: (value) => url.set({ kind: alertKinds.filter((kind) => value.includes(kind)) }),
              },
              {
                id: "device",
                label: "Device",
                options: device ? [{ value: device, label: filteredDevice ?? "One device" }] : [],
                value: device ? [device] : [],
                onChange: (value) => url.set({ device: value[0] }),
                control: (
                  <SearchableSelect
                    label="Device"
                    className="w-full"
                    value={device ?? ""}
                    selectedLabel={device ? filteredDevice : "All devices"}
                    options={[
                      { value: "", label: "All devices" },
                      ...(devices.data?.data ?? []).map((item) => ({ value: item.uuid, label: item.name })),
                    ]}
                    search={deviceSearch}
                    onSearchChange={(value) => {
                      setDeviceSearch(value);
                      setDevicePage(1);
                    }}
                    page={devicePage}
                    onPageChange={setDevicePage}
                    hasNextPage={devicePage < (devices.data?.meta.last_page ?? 1)}
                    loading={devices.isFetching}
                    onChange={(value) => url.set({ device: value })}
                  />
                ),
              },
              {
                id: "place",
                label: "Place",
                options: entity ? [{ value: entity, label: placeEntity.data?.path ?? "One place" }] : [],
                value: entity ? [entity] : [],
                onChange: (value) => url.set({ entity: value[0] }),
                control: (
                  <EntityPicker
                    org={org}
                    label="Place, and below"
                    className="w-full"
                    value={entity ?? ""}
                    selectedLabel={placeEntity.data?.path}
                    none="Anywhere"
                    placeholder="Anywhere"
                    onChange={(value) => url.set({ entity: value })}
                  />
                ),
              },
              {
                id: "workflow",
                label: "Workflow",
                options: workflow ? [{ value: workflow, label: filteredWorkflow ?? "One workflow" }] : [],
                value: workflow ? [workflow] : [],
                onChange: (value) => url.set({ workflow: value[0] }),
                control: (
                  <SearchableSelect
                    label="Workflow"
                    className="w-full"
                    value={workflow ?? ""}
                    selectedLabel={workflow ? filteredWorkflow : "All workflows"}
                    options={[
                      { value: "", label: "All workflows" },
                      ...(workflows.data?.data ?? []).map((item) => ({ value: item.uuid, label: item.name })),
                    ]}
                    search={workflowSearch}
                    onSearchChange={(value) => {
                      setWorkflowSearch(value);
                      setWorkflowPage(1);
                    }}
                    page={workflowPage}
                    onPageChange={setWorkflowPage}
                    hasNextPage={workflowPage < (workflows.data?.meta.last_page ?? 1)}
                    loading={workflows.isFetching}
                    onChange={(value) => url.set({ workflow: value })}
                  />
                ),
              },
              {
                id: "assignee",
                label: "Assignee",
                options: [{ value: "me", label: "Me" }],
                value: mine ? ["me"] : [],
                onChange: (value) => url.set({ assignee: value[0] }),
                control: (
                  <Field orientation="horizontal" className="w-auto">
                    <Checkbox
                      id="alerts-mine"
                      checked={mine}
                      onCheckedChange={(checked) => url.set({ assignee: checked === true ? "me" : null })}
                    />
                    <FieldLabel htmlFor="alerts-mine" className="font-normal">
                      Assigned to me
                    </FieldLabel>
                  </Field>
                ),
              },
              {
                id: "muted",
                label: "Muted",
                options: [{ value: "1", label: "Muted only" }],
                value: muted ? ["1"] : [],
                onChange: (value) => url.set({ muted: value[0] }),
                control: (
                  <Field orientation="horizontal" className="w-auto">
                    <Checkbox
                      id="alerts-muted"
                      checked={muted}
                      onCheckedChange={(checked) => url.set({ muted: checked === true ? "1" : null })}
                    />
                    <FieldLabel htmlFor="alerts-muted" className="font-normal">
                      Opened while muted
                    </FieldLabel>
                  </Field>
                ),
              },
              {
                id: "repeats",
                label: "Repeats",
                options: [{ value: "individual", label: "Individual" }],
                value: grouped ? [] : ["individual"],
                onChange: (value) => url.set({ view: value[0] }),
                control: (
                  <div className="flex flex-col gap-1.5">
                    <span aria-hidden="true" className="text-sm leading-snug font-medium">Repeats</span>
                    <SegmentedControl
                      aria-label="Repeats"
                      value={grouped ? "grouped" : "individual"}
                      onValueChange={(value) => value && url.set({ view: value === "grouped" ? null : value })}
                    >
                      <SegmentedControlItem value="grouped">Grouped</SegmentedControlItem>
                      <SegmentedControlItem value="individual">Individual</SegmentedControlItem>
                    </SegmentedControl>
                  </div>
                ),
              },
            ]}
            // Individual alerts are the same alerts laid out one by one, not a match.
            filtered={filterKeys.some((key) => key !== "view" && params.has(key))}
            onReset={() => url.clear(filterKeys)}
            sort={{
              value: [{ id: "activated", desc: params.get("sort") !== "activated" }],
              onChange: (next) => url.set({ sort: next[0]?.desc === false ? "activated" : null }),
            }}
            pagination={{
              page: pageNumber,
              pageSize,
              total,
              pageCount: query.data?.meta.last_page,
              onPageChange: (next) => url.set({ page: next > 1 ? String(next) : null }),
              onPageSizeChange: (next) => url.set({ per_page: next === 25 ? null : String(next) }),
            }}
            selectable={capabilities.manage}
            canSelect={(row) => waiting(row) > 0 && !acknowledge.isPending}
            selection={{
              value: chosen.map((row) => row.key),
              onChange: (ids) => setPicked({ key: listKey, ids }),
            }}
            bulkAction={() => (
              <Button
                size={phone ? "default" : "sm"}
                disabled={!pending || acknowledge.isPending}
                onClick={() => (pending > 1 ? setConfirm(true) : acknowledge.mutate())}
              >
                {acknowledge.isPending ? "Acknowledging…" : `Acknowledge selected (${pending.toLocaleString()})`}
              </Button>
            )}
            // Tabs count alerts and rows are sources, so say how the two add up.
            note={grouped && alerts !== undefined && alerts > total ? `${plural(alerts, "alert")}, repeats grouped` : undefined}
            refreshSeconds={5}
            empty={<EmptyState inset icon={<BellIcon />} title={empty[0]} description={empty[1]} />}
          />
          <Confirm
            open={confirm}
            title={`Acknowledge ${plural(pending, "alert")}?`}
            description={
              grouped
                ? `Acknowledges every unacknowledged ${condition === "all" ? "" : `${condition} `}alert of the ${plural(chosen.length, "selected source")}. This records that you have seen them; it does not clear active conditions.`
                : "This records that you have seen the selected alerts; it does not clear active conditions."
            }
            action="Acknowledge"
            destructive={false}
            onClose={() => setConfirm(false)}
            onConfirm={() => acknowledge.mutateAsync()}
          />
          <RecordSheet
            open={Boolean(selected)}
            onClose={() => navigate(list + search)}
            title="Alert"
            position={at < 0 ? undefined : `${((pageNumber - 1) * pageSize + at + 1).toLocaleString()} of ${total.toLocaleString()}`}
            previous={at < 0 ? undefined : { label: "Previous alert", onSelect: step(-1) }}
            next={at < 0 ? undefined : { label: "Next alert", onSelect: step(1) }}
            actions={
              <>
                <ToolbarButton icon={<SparklesIcon />} label="Ask the assistant" onClick={() => openPanel("ask")} />
                <ToolbarButton icon={<BookOpenIcon />} label="Help" onClick={() => openPanel("page")} />
              </>
            }
            returnFocus={() => document.querySelector<HTMLElement>(`[data-row-link][href*="${shown}"]`)}
          >
            {detail}
          </RecordSheet>
        </div>
      )}
    </Inbox>
  );
}
