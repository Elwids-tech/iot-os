import { RelativeTime } from "@iot-os/ui/components/freshness";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import type {
  Alert as AlertItem,
  AlertDelivery,
  ConnectivityAlert,
  Dashboard,
} from "@iot-os/api-client";
import { Alert, AlertDescription, AlertTitle } from "@iot-os/ui/components/alert";
import { Button } from "@iot-os/ui/components/button";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@iot-os/ui/components/collapsible";
import { DataTable, RowLink, type DataColumn } from "@iot-os/ui/components/data-table";
import { PhoneList } from "@iot-os/ui/components/phone-list";
import { PageHeader } from "@iot-os/ui/components/page-header";
import { Panel, PanelContent, PanelHeader } from "@iot-os/ui/components/panel";
import { SearchableSelect } from "@iot-os/ui/components/searchable-select";
import { Skeleton } from "@iot-os/ui/components/skeleton";
import { keepToastsAbove } from "@iot-os/ui/components/sonner";
import { Status, StatusMark, type StatusTone } from "@iot-os/ui/components/status-mark";
import { Textarea } from "@iot-os/ui/components/textarea";
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile";
import { useNow } from "@iot-os/ui/hooks/use-now";
import { formatAge, formatDateTime } from "@iot-os/ui/lib/format";
import { statusOf } from "@iot-os/ui/lib/status";
import { PropertyList } from "@iot-os/ui/templates/entity-page";
import { BellOffIcon, CheckIcon, ChevronDownIcon, SparklesIcon } from "lucide-react";
import { useAvailability } from "../assistant/availability";
import { useAssistantActions } from "../assistant/session";
import { Confirm, LoadError, RequestError } from "../components/forms";
import { useDashboardCapabilities } from "../dashboards/access";
import { formatDuration } from "../devices/model";
import { DeviceEmpty, DevicePages, devicePath, useDeviceOrganization } from "../devices/shared";
import { api } from "../lib/api";
import { useUnsavedContribution } from "../lib/unsaved";
import { severityOf } from "./AlertRow";
import { alertBellKeys } from "./bell/model";
import {
  alertDuration,
  alertSpan,
  alertTitle,
  isAlertId,
  kindLabel,
  mayAcknowledge,
  sameSubject,
  subjectQuery,
  thresholdSource,
  thresholdText,
} from "./model";
import { notificationsPath } from "./NotificationSettings";
import { acknowledgeListed, clock, conditionMark, isNotFound, plural, refreshAlerts, subjectPath } from "./shared";
import { TriggerSummary } from "./Trigger";
import { clientId } from "../lib/client-id";

/** Other occurrences of the alert's source (its workflow on its device, or its offline subject), with acknowledging every cleared one at once. */
function SourceOccurrences({
  alert,
  search,
  Heading,
}: {
  alert: AlertItem;
  search: string;
  Heading: "h2" | "h3";
}) {
  const { org, capabilities } = useDeviceOrganization();
  const cache = useQueryClient();
  const phone = useIsMobile();
  const [confirm, setConfirm] = useState(false);
  const workflow = alert.kind === "workflow";
  // Connectivity sources are found through a device they list and matched by subject here.
  const source = workflow
    ? new URLSearchParams({ workflow: alert.workflow_uuid, device: alert.device_uuid })
    : subjectQuery(alert);
  const recent = `${source}&per_page=${workflow ? 5 : 100}`;
  const occurrences = useQuery({
    queryKey: ["alerts", org, recent],
    queryFn: () => api.alerts(org, recent),
    refetchInterval: 10000,
  });
  const waitingQuery = `${source}&condition=cleared&acknowledged=0&per_page=1`;
  const waiting = useQuery({
    queryKey: ["alerts", org, "count", waitingQuery],
    queryFn: () => api.alerts(org, waitingQuery),
    enabled: capabilities.manage && workflow,
    refetchInterval: 10000,
  });
  const matching = workflow
    ? (occurrences.data?.data ?? [])
    : (occurrences.data?.data ?? []).filter((item) => sameSubject(item, alert));
  const clearedWaiting = matching.filter((item) => item.condition === "cleared" && !item.acknowledged_at);
  const acknowledge = useMutation({
    mutationFn: async () =>
      alert.kind === "workflow"
        ? (
            await api.acknowledgeAlerts(org, {
              workflow_uuid: alert.workflow_uuid,
              device_uuid: alert.device_uuid,
              condition: "cleared",
            })
          ).acknowledged
        : acknowledgeListed(org, clearedWaiting.map((item) => item.uuid)),
    onSettled: () => void refreshAlerts(cache, org),
  });
  const total = workflow ? (occurrences.data?.meta.total ?? 0) : matching.length;
  if (total < 2) return null;
  const cleared = workflow ? (waiting.data?.meta.total ?? 0) : clearedWaiting.length;
  const list = `/organizations/${org}/alerts`;
  const all = new URLSearchParams({ view: "individual", condition: "all" });
  if (workflow) {
    all.set("workflow", alert.workflow_uuid);
    all.set("device", alert.device_uuid);
  } else {
    all.set("kind", alert.kind);
    if (source.get("device")) all.set("device", source.get("device")!);
  }
  const subject = workflow ? null : alert.subject.type === "adapter" ? "connection" : alert.subject.type;
  return (
    // Open where there is room for it; phones start with the heading alone.
    <Collapsible asChild defaultOpen={!phone}>
    <Panel aria-labelledby="alert-occurrences" className="px-4 py-3">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <div className="mr-auto flex min-w-0 flex-col items-start gap-0.5">
          <Heading id="alert-occurrences" className="text-body font-medium">
            <CollapsibleTrigger asChild>
              <Button
                variant="link"
                className="link-target group/occurrences h-auto gap-1 p-0 text-foreground whitespace-normal text-start"
              >
                {workflow
                  ? `Raised ${plural(total, "time")} on this device`
                  : `This ${subject} has gone offline ${plural(total, "time")}`}
                <ChevronDownIcon
                  aria-hidden="true"
                  className="transition-transform group-data-[state=open]/occurrences:rotate-180"
                />
              </Button>
            </CollapsibleTrigger>
          </Heading>
          {capabilities.manage && cleared > 0 && (
            <p className="text-meta text-muted-foreground">
              {cleared.toLocaleString()} cleared {cleared === 1 ? "occurrence is" : "occurrences are"} unacknowledged.
            </p>
          )}
          {acknowledge.isSuccess && !acknowledge.isPending && (
            <p role="status" className="text-meta">
              Acknowledged {plural(acknowledge.data, "cleared alert")}.
            </p>
          )}
        </div>
        <Link className="text-body underline underline-offset-4 link-target" to={`${list}?${all}`}>
          Show all {workflow ? total.toLocaleString() : ""}
        </Link>
        {capabilities.manage && cleared > 0 && (
          <Button
            variant="outline"
            size="sm"
            disabled={acknowledge.isPending}
            onClick={() => (cleared > 1 ? setConfirm(true) : acknowledge.mutate())}
          >
            {acknowledge.isPending
              ? "Acknowledging…"
              : `Acknowledge all cleared (${cleared.toLocaleString()})`}
          </Button>
        )}
      </div>
      {!confirm && <RequestError error={acknowledge.error} />}
      <CollapsibleContent>
        <ol aria-label="Recent occurrences" className="mt-3 grid grid-cols-[minmax(0,1fr)_auto_auto] gap-x-4 border-t pt-1 text-body max-md:flex max-md:flex-col">
          {matching.slice(0, 5).map((item) => (
            <li
              key={item.uuid}
              className="col-span-3 grid grid-cols-subgrid items-baseline border-b py-1.5 last:border-b-0 last:pb-0 max-md:flex max-md:flex-wrap max-md:gap-x-3"
            >
              {item.uuid === alert.uuid ? (
                <span className="font-medium">Occurrence {item.episode} (this alert)</span>
              ) : (
                <Link className="underline underline-offset-4 link-target" to={`${list}/${item.uuid}${search}`}>
                  Occurrence {item.episode}
                </Link>
              )}
              <span className="text-meta">{conditionMark(item)}</span>
              <span className="text-right text-meta text-muted-foreground tabular-nums">
                {alertSpan(item)} ·{" "}
                {item.acknowledged_at ? "Acknowledged" : <span className={item.cleared_at ? "text-foreground" : "text-warning"}>Unacknowledged</span>}
              </span>
            </li>
          ))}
        </ol>
      </CollapsibleContent>
      <Confirm
        open={confirm}
        title={`Acknowledge ${plural(cleared, "cleared alert")}?`}
        description={
          workflow
            ? "Records that you have seen every cleared, unacknowledged occurrence of this workflow on this device. Active occurrences stay unacknowledged for review."
            : `Records that you have seen every cleared, unacknowledged occurrence of this ${subject} going offline. Active occurrences stay unacknowledged for review.`
        }
        action="Acknowledge"
        destructive={false}
        onClose={() => setConfirm(false)}
        onConfirm={() => acknowledge.mutateAsync()}
      />
    </Panel>
    </Collapsible>
  );
}

/** A connectivity alert's subject, linked where it lives in the portal. */
function SubjectName({ org, subject }: { org: string; subject: ConnectivityAlert["subject"] }) {
  const path = subjectPath(org, subject);
  return path ? (
    <Link className="underline underline-offset-4 link-target" to={path}>
      {subject.name}
    </Link>
  ) : (
    <>{subject.name}</>
  );
}

/**
 * What a connectivity alert knows about going offline (spec 018): cause, last heard and observed,
 * the threshold and where it came from; a gateway alert lists the devices behind it.
 */
function OfflineDetails({ alert, Heading }: { alert: ConnectivityAlert; Heading: "h2" | "h3" }) {
  const { org } = useDeviceOrganization();
  const phone = useIsMobile();
  // A phone shows the first few, so the facts under them stay near.
  const [every, setEvery] = useState(false);
  const few = phone && !every && alert.devices.length > 5;
  const unlisted =
    alert.devices_total > alert.devices.length
      ? `Showing ${alert.devices.length.toLocaleString()} of ${alert.devices_total.toLocaleString()} devices, by name.`
      : undefined;
  const columns: DataColumn<{ uuid: string; name: string }>[] = [
    {
      id: "device",
      header: "Device",
      mobile: "title",
      sortable: true,
      value: (device) => device.name,
      cell: (device) => <RowLink to={devicePath(org, device.uuid)}>{device.name}</RowLink>,
    },
  ];
  const time = (at: string | null, never: string) =>
    at ? (
      <>
        {formatDateTime(at)}
        <span className="block text-xs text-muted-foreground">
          <RelativeTime at={at} never={null} />
        </span>
      </>
    ) : (
      <span className="text-muted-foreground">{never}</span>
    );
  const threshold = thresholdText(alert);
  const since = alert.offline_since ?? alert.activated_at;
  // An override whose release did not arrive (spec 040): nothing is offline, and what to do is on the Overrides page.
  if (alert.kind === "override_unreleased")
    return (
      <Panel>
        <PanelContent className="flex flex-col gap-3">
          <p className="text-heading font-normal">
            {alert.condition === "active"
              ? `${alert.subject.name} is still out of automatic. Its override was due to end${since ? ` at ${formatDateTime(since)}` : ""}, and the release did not arrive.`
              : `${alert.subject.name} stayed out of automatic after its override was due to end${since ? ` at ${formatDateTime(since)}` : ""}. It has since been put back.`}
          </p>
          {alert.condition === "active" && (
            <p className="text-body text-muted-foreground">
              Nothing tries again on its own.{" "}
              <Link className="underline underline-offset-4 link-target" to={`/organizations/${org}/overrides`}>
                Open Overrides
              </Link>{" "}
              to see why and to release it.
            </p>
          )}
        </PanelContent>
      </Panel>
    );
  const muted = alert.muted && (
    <Alert>
      <BellOffIcon />
      <AlertTitle>Opened while muted</AlertTitle>
      <AlertDescription>
        {alert.condition === "active"
          ? "It is left out of the list of alerts until the mute ends, and shows there then if it is still offline."
          : "It cleared before the mute ended, so the list of alerts never showed it."}
      </AlertDescription>
    </Alert>
  );
  return (
    <>
      {!phone && muted}
      <Panel>
        <PanelContent className="flex flex-col gap-3">
          <p className="text-heading font-normal">
            {alert.condition === "active"
              ? `${alert.subject.name} has been offline${since ? ` since ${formatDateTime(since)}` : ""}.`
              : `${alert.subject.name} was offline${since ? ` from ${formatDateTime(since)}` : ""}${alert.cleared_at ? ` to ${formatDateTime(alert.cleared_at)}` : ""}.`}
          </p>
          <p className="flex flex-wrap gap-x-2 text-body text-muted-foreground">
            {alert.cause && <span>{statusOf(alert.cause, "offline_cause").label}</span>}
            <span>
              {alert.last_seen_at ? (
                <>
                  Last heard <RelativeTime at={alert.last_seen_at} never={null} />
                </>
              ) : (
                "Never heard from"
              )}
            </span>
            {threshold && <span>Offline after {threshold}</span>}
          </p>
          <Collapsible>
            <Heading className="text-body font-medium">
              <CollapsibleTrigger asChild>
                <Button variant="link" size="sm" className="link-target group/offline h-auto gap-1 p-0">
                  Offline details
                  <ChevronDownIcon
                    aria-hidden="true"
                    className="transition-transform group-data-[state=open]/offline:rotate-180"
                  />
                </Button>
              </CollapsibleTrigger>
            </Heading>
            <CollapsibleContent>
              <p className="pt-2 text-meta text-muted-foreground">
                Times are when the platform received data, unless they say observed.
              </p>
          <PropertyList
            items={[
              { label: "Cause", value: alert.cause ? statusOf(alert.cause, "offline_cause").label : "Not recorded" },
              { label: "Offline since", value: time(alert.offline_since, "Not recorded") },
              { label: "Last heard", value: time(alert.last_seen_at, "Never") },
              ...(alert.last_observed_at
                ? [{ label: "Last reading observed", value: time(alert.last_observed_at, "Unknown") }]
                : []),
              {
                label: "Offline after",
                value: threshold ? (
                  <>
                    {threshold}
                    <span className="block text-xs text-muted-foreground">{thresholdSource(alert)}</span>
                  </>
                ) : (
                  <span className="text-muted-foreground">Not in effect yet (still learning how often it reports)</span>
                ),
              },
              ...(alert.reporting_interval_seconds !== null
                ? [{ label: "Reporting interval", value: `About ${formatDuration(alert.reporting_interval_seconds)}` }]
                : []),
              ...(alert.poll_interval_seconds !== null
                ? [{ label: "Poll interval", value: formatDuration(alert.poll_interval_seconds) }]
                : []),
              ...(alert.grace_seconds !== null
                ? [{ label: "Grace period", value: formatDuration(alert.grace_seconds) }]
                : []),
            ]}
          />
            </CollapsibleContent>
          </Collapsible>
        </PanelContent>
      </Panel>
      {phone && muted}
      {alert.kind !== "device_offline" && (
        <section aria-labelledby="alert-affected" className="flex flex-col gap-3">
          <Heading id="alert-affected" className="text-sm font-semibold">
            Affected devices
          </Heading>
          {phone ? (
            <PhoneList
              label="Affected devices"
              noun={["device", "devices"]}
              sections={[{ id: "all", rows: few ? alert.devices.slice(0, 5) : alert.devices }]}
              rowKey={(device) => device.uuid}
              rowHref={(device) => devicePath(org, device.uuid)}
              row={(device) => ({ title: device.name, lines: [] })}
              empty={<DeviceEmpty title="No devices listed" />}
            >
              {unlisted && !few && <p className="text-meta text-muted-foreground">{unlisted}</p>}
            </PhoneList>
          ) : (
            <DataTable
              id="alert-affected-devices"
              label="Affected devices"
              noun={["device", "devices"]}
              rows={alert.devices}
              rowKey={(device) => device.uuid}
              rowHref={(device) => devicePath(org, device.uuid)}
              columns={columns}
              empty={<DeviceEmpty title="No devices listed" />}
              note={unlisted}
            />
          )}
          {few && (
            <Button variant="outline" onClick={() => setEvery(true)}>
              Show all {alert.devices.length.toLocaleString()}
            </Button>
          )}
        </section>
      )}
    </>
  );
}

const sentence = (value: string) =>
  value.charAt(0).toUpperCase() + value.slice(1).replaceAll("_", " ");
const usesDevice = (dashboard: Dashboard, device: string) =>
  dashboard.widgets.some(
    (widget) =>
      widget.config.sources?.some((source) => source.device_uuid === device) ||
      widget.config.devices?.some((item) => item.device_uuid === device),
  );

/** A fact of the alert: label over value, and on phones a label and value row. */
function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="min-w-0 md:rounded-panel md:bg-card md:px-4 md:py-3 md:shadow-panel max-md:flex max-md:flex-wrap max-md:items-baseline max-md:gap-x-4 max-md:border-b max-md:py-2.5 max-md:last:border-0">
      <dt className="text-xs text-muted-foreground max-md:w-28">{label}</dt>
      {/* Large text leaves no room beside the label: the value goes below it. */}
      <dd className="mt-0.5 break-words max-md:mt-0 max-md:min-w-32 max-md:flex-1">{children}</dd>
    </div>
  );
}

/**
 * Email and push deliveries (spec 033): a table from 768 px, phone cards below (recipient,
 * status, the rest as lines). On phones the diagnostic and Retry sit under the recipient.
 */
const deliveryColumns = (
  retry: (delivery: AlertDelivery) => void,
): DataColumn<AlertDelivery>[] => {
  const retryButton = (item: AlertDelivery) =>
    item.status === "failed" && (
      <Button variant="outline" size="sm" onClick={() => retry(item)}>
        {item.channel === "push" ? "Retry push" : "Retry email"}
      </Button>
    );
  return [
    {
      id: "recipient",
      header: "Recipient",
      mobile: "title",
      hideable: false,
      value: (item) => item.recipient_name,
      cell: (item) => (
        <>
          <span className="max-md:font-medium">{item.recipient_name}</span>
          {item.diagnostic && (
            <span className="block text-meta text-muted-foreground md:hidden">{item.diagnostic}</span>
          )}
          {item.status === "failed" && <div className="mt-2 md:hidden">{retryButton(item)}</div>}
        </>
      ),
    },
    {
      id: "channel",
      header: "Channel",
      mobile: "meta",
      hideable: false,
      cell: (item) => (item.channel === "push" ? "Push" : "Email"),
    },
    {
      id: "type",
      header: "Type",
      mobile: "meta",
      hideable: false,
      cell: (item) => (item.type === "activated" ? "Activation" : "Recovery"),
    },
    {
      id: "status",
      header: "Status",
      mobile: "badge",
      hideable: false,
      className: "whitespace-normal",
      cell: (item) => (
        <>
          <Status value={item.status} domain="delivery" />
          {item.diagnostic && (
            <span className="block text-xs text-muted-foreground max-md:hidden">{item.diagnostic}</span>
          )}
        </>
      ),
    },
    {
      id: "devices",
      header: "Devices",
      align: "end",
      mobile: "meta",
      hideable: false,
      className: "tabular-nums",
      // Push only: the devices whose push service accepted the latest attempt.
      cell: (item) =>
        item.channel === "push" && item.devices_total !== null ? `${item.devices_reached ?? 0} of ${item.devices_total}` : "",
    },
    {
      id: "attempts",
      header: "Attempts",
      align: "end",
      mobile: "meta",
      hideable: false,
      className: "tabular-nums",
      cell: (item) => item.attempts,
    },
    {
      id: "last",
      header: "Last attempt",
      align: "end",
      mobile: "meta",
      hideable: false,
      className: "text-muted-foreground tabular-nums",
      cell: (item) => {
        const last = item.history.at(-1)?.created_at ?? null;
        return last ? <RelativeTime at={last} never={null} /> : "None";
      },
    },
    {
      id: "action",
      header: "Action",
      headerHidden: true,
      align: "end",
      mobile: "hidden",
      hideable: false,
      cell: retryButton,
    },
  ];
};

/** How a delivery attempt ended, as the timeline says it. */
function attemptOutcome(channel: AlertDelivery["channel"], status: string) {
  if (channel !== "push") return status === "accepted" ? "accepted by mail server" : "transport failed, outcome uncertain";
  return (
    {
      accepted: "accepted by the push service",
      gone: "device no longer subscribed, removed",
      rejected: "refused by the push service",
    } as Record<string, string>
  )[status] ?? "push service didn't answer";
}

/** A comment being written, and the alert it is for. */
export type CommentDraft = { alert: string; uuid: string; body: string };

/**
 * One alert: in a sheet over the list, or on phones a page of its own with `back`. The
 * list keeps the comment being written, so it survives the change from one to the other
 * when a phone is turned.
 */
export function AlertDetail({
  id,
  search,
  back,
  draft,
  onDraft,
}: {
  id: string;
  search: string;
  back?: string;
  draft: CommentDraft | null;
  onDraft: (draft: CommentDraft | null) => void;
}) {
  const phone = Boolean(back);
  const now = useNow();
  const assistant = useAssistantActions();
  const { org, capabilities, query: organization } = useDeviceOrganization();
  const asks = useAvailability(org, phone).data?.enabled;
  const canViewDashboards = useDashboardCapabilities(org).view;
  const cache = useQueryClient();
  const comment = draft?.alert === id ? draft : { alert: id, uuid: "", body: "" };
  const [page, setPage] = useState(1);
  const [retry, setRetry] = useState<AlertDelivery | null>(null);
  const [memberSearch, setMemberSearch] = useState("");
  const [memberPage, setMemberPage] = useState(1);
  useUnsavedContribution(Boolean(comment.body));
  const query = useQuery({
    queryKey: ["alert", org, id],
    queryFn: () => api.alert(org, id),
    enabled: capabilities.view && isAlertId(id),
    refetchInterval: (current) => (isNotFound(current.state.error) ? false : 5000),
  });
  const alert = query.data;
  const missing = !isAlertId(id) || isNotFound(query.error);
  // Opening an alert reads its notifications in your bell (spec 022), once per alert shown.
  const readFor = useRef<string | null>(null);
  useEffect(() => {
    if (!alert || readFor.current === alert.uuid) return;
    readFor.current = alert.uuid;
    void api
      .markAlertNotificationsRead(org, { alert_uuid: alert.uuid })
      .then((summary) => cache.setQueryData(alertBellKeys.summary(org), summary))
      .catch(() => undefined)
      .finally(() => void cache.invalidateQueries({ queryKey: alertBellKeys.list(org) }));
  }, [org, alert?.uuid]);
  const comments = useQuery({
    queryKey: ["alert-comments", org, id, page],
    queryFn: () => api.alertComments(org, id, page),
    enabled: capabilities.view && !missing,
  });
  const deliveries = useQuery({
    queryKey: ["alert-deliveries", org, id],
    queryFn: () => api.alertDeliveries(org, id),
    enabled: capabilities.manage && !missing,
    refetchInterval: 5000,
  });
  const dashboards = useQuery({
    queryKey: ["dashboards", org],
    queryFn: () => api.dashboards(org),
    enabled: canViewDashboards && Boolean(alert),
    staleTime: 60000,
  });
  const members = useQuery({
    queryKey: [
      "notification-recipients",
      org,
      alert?.workflow_uuid,
      memberSearch,
      memberPage,
    ],
    queryFn: () =>
      api.notificationRecipients(
        org,
        alert!.workflow_uuid!,
        memberSearch,
        memberPage,
      ),
    enabled: capabilities.manage && Boolean(alert?.workflow_uuid),
  });
  // Connectivity alerts have no workflow to list members from: they can be taken or released.
  const session = useQuery({
    queryKey: ["session"],
    queryFn: () => api.me(),
    staleTime: Infinity,
    enabled: capabilities.manage && alert?.kind !== undefined && alert.kind !== "workflow",
  });
  const assignees =
    alert && alert.kind !== "workflow"
      ? [
          ...(session.data ? [{ id: session.data.id, name: `${session.data.name} (me)` }] : []),
          ...(alert.assignee && alert.assignee.id !== session.data?.id ? [alert.assignee] : []),
        ]
      : (members.data?.data ?? []);
  const updated = (data: AlertItem) => {
    cache.setQueryData(["alert", org, id], data);
    void cache.invalidateQueries({ queryKey: ["alerts", org] });
    // The number on the phone's Alerts tab.
    void cache.invalidateQueries({ queryKey: alertBellKeys.summary(org) });
  };
  const acknowledge = useMutation({
    mutationFn: () => api.acknowledgeAlert(org, id),
    onSuccess: updated,
  });
  const assign = useMutation({
    mutationFn: (user: number | null) => api.assignAlert(org, id, user),
    onSuccess: updated,
  });
  const addComment = useMutation({
    mutationFn: () => api.addAlertComment(org, id, { uuid: comment.uuid, body: comment.body }),
    onSuccess: () => {
      onDraft(null);
      void cache.invalidateQueries({ queryKey: ["alert-comments", org, id] });
    },
  });
  // A link to an alert that is gone or no longer yours names nothing about it.
  const title = alert ? alertTitle(alert) : "Alert";
  const occurrence = alert ? `Occurrence ${alert.episode}` : undefined;
  const headline = alert ? (alert.kind === "workflow" ? alert.workflow_name : kindLabel(alert.kind)) : "";
  // Open where there is room; on phones a failed delivery opens it, since that is where Retry is. A choice made by hand wins.
  const [deliveryOpen, setDeliveryOpen] = useState<boolean>();
  const failedDelivery = (deliveries.data?.data ?? []).some((item) => item.status === "failed");
  // Sections sit under the page h1 on phones and under the sheet's own headings otherwise.
  const Heading = back ? "h2" : "h3";
  const settings = alert?.workflow_uuid ? `${notificationsPath(org)}/${alert.workflow_uuid}` : "";
  const deviceUuids = alert
    ? alert.kind === "workflow"
      ? [alert.device_uuid]
      : alert.devices.map((device) => device.uuid)
    : [];
  const usedIn =
    alert && dashboards.data
      ? dashboards.data.filter((dashboard) =>
          deviceUuids.some((device) => usesDevice(dashboard, device)),
        )
      : [];
  const timeline: {
    key: string;
    at: string;
    tone: StatusTone;
    text: string;
    detail?: string;
  }[] = [];
  if (alert?.activated_at)
    timeline.push({
      key: "activated",
      at: alert.activated_at,
      tone: "warning",
      text: "Activated",
    });
  for (const delivery of deliveries.data?.data ?? [])
    for (const attempt of delivery.history)
      timeline.push({
        key: `${delivery.uuid}-${attempt.attempt}`,
        at: attempt.created_at,
        tone: attempt.status === "accepted" ? "good" : "critical",
        text: `${delivery.type === "activated" ? "Activation" : "Recovery"} ${delivery.channel === "push" ? "push" : "email"} to ${delivery.recipient_name}${attempt.device_label ? ` · ${attempt.device_label}` : ""}`,
        detail: `Attempt ${attempt.attempt} · ${attemptOutcome(delivery.channel, attempt.status)}`,
      });
  for (const delivery of deliveries.data?.data ?? []) {
    const at = delivery.type === "activated" ? alert?.activated_at : alert?.cleared_at;
    if (delivery.history.length || !at) continue;
    const state = statusOf(delivery.status, "delivery");
    timeline.push({
      key: `${delivery.uuid}-unsent`,
      at,
      tone: state.tone,
      text: `${delivery.type === "activated" ? "Activation" : "Recovery"} ${delivery.channel === "push" ? "push" : "email"} to ${delivery.recipient_name}: ${state.label.toLowerCase()}`,
      detail: delivery.diagnostic ?? undefined,
    });
  }
  if (alert?.acknowledged_at)
    timeline.push({
      key: "acknowledged",
      at: alert.acknowledged_at,
      tone: "good",
      text: `Acknowledged by ${alert.acknowledged_by_name ?? "a former member"}`,
    });
  if (alert?.assigned_at && alert.assignee)
    timeline.push({
      key: "assigned",
      at: alert.assigned_at,
      tone: "info",
      text: `Assigned to ${alert.assignee.name}`,
    });
  for (const item of comments.data?.data ?? [])
    timeline.push({
      key: item.uuid,
      at: item.created_at,
      tone: "muted",
      text: `Comment by ${item.author_name}`,
      detail: item.body,
    });
  if (alert?.cleared_at)
    timeline.push({
      key: "cleared",
      at: alert.cleared_at,
      tone: "muted",
      text: alert.stopped_reason
        ? "Stopped"
        : alert.kind === "workflow"
          ? "Cleared"
          : alert.kind === "override_unreleased"
            ? "Cleared, back in automatic"
            : "Cleared, back online",
      detail: alert.stopped_reason ? statusOf(alert.stopped_reason, "offline_stop").label : undefined,
    });
  timeline.sort((a, b) => Date.parse(a.at) - Date.parse(b.at));
  const where =
    alert?.kind !== "workflow" ? (
      alert && <SubjectName org={org} subject={alert.subject} />
    ) : alert.device_name ? (
      <Link className="underline underline-offset-4 link-target" to={devicePath(org, alert.device_uuid)}>
        {alert.device_name}
      </Link>
    ) : (
      "Device not found"
    );
  const place = alert && (alert.place?.path ?? alert.site?.name);
  const mine = alert && mayAcknowledge(alert, capabilities);
  // The parts both layouts have, in an order of their own.
  const assignee = alert && (
    <SearchableSelect
      label="Assignee"
      labelHidden
      className="w-full md:w-52"
      value={alert.assignee ? String(alert.assignee.id) : ""}
      selectedLabel={alert.assignee?.name ?? "Unassigned"}
      options={[
        { value: "", label: "Unassigned" },
        ...assignees.map((member) => ({
          value: String(member.id),
          label: member.name,
        })),
      ]}
      search={memberSearch}
      onSearchChange={(value) => {
        setMemberSearch(value);
        setMemberPage(1);
      }}
      page={memberPage}
      onPageChange={setMemberPage}
      hasNextPage={memberPage < (members.data?.meta.last_page ?? 1)}
      loading={members.isFetching}
      disabled={assign.isPending}
      onChange={(value) => assign.mutate(value ? Number(value) : null)}
    />
  );
  const stopped = alert && (
    <>
      {alert.stopped_reason ? (
        <Alert>
          <AlertTitle>Monitoring stopped</AlertTitle>
          <AlertDescription>
            {statusOf(alert.stopped_reason, "offline_stop").label}. The alert ended
            without the {alert.subject?.type === "adapter" ? "connection" : alert.subject?.type ?? "device"} coming back, so no recovery is recorded.
          </AlertDescription>
        </Alert>
      ) : null}
      {alert.execution_stopped_reason ? (
        <Alert>
          <AlertTitle>Execution stopped</AlertTitle>
          <AlertDescription>
            {sentence(alert.execution_stopped_reason)}. This alert keeps
            its last condition; stopping execution does not clear it.
          </AlertDescription>
        </Alert>
      ) : null}
    </>
  );
  const facts = alert && (
    <>
      <Fact label="Activated">
        {alert.activated_at ? (
          <>
            {formatDateTime(alert.activated_at)}
            <span className="block text-meta text-muted-foreground">
              <RelativeTime at={alert.activated_at} never={null} />
            </span>
          </>
        ) : (
          "Not recorded"
        )}
      </Fact>
      {alert.cleared_at && (
        <Fact label={alert.stopped_reason ? "Stopped" : "Cleared"}>
          {formatDateTime(alert.cleared_at)}
        </Fact>
      )}
      <Fact label="Acknowledgement">
        {alert.acknowledged_at ? (
          <>
            <StatusMark tone="good">Acknowledged</StatusMark>
            <span className="block text-meta text-muted-foreground">
              {alert.acknowledged_by_name ?? "A former member"} ·{" "}
              <RelativeTime at={alert.acknowledged_at} never={null} />
            </span>
          </>
        ) : (
          <StatusMark tone={alert.cleared_at ? "muted" : "warning"}>Unacknowledged</StatusMark>
        )}
      </Fact>
      {!capabilities.manage && (
        <Fact label={phone ? "Assigned to" : "Assignee"}>
          {alert.assignee ? alert.assignee.name : "Unassigned"}
        </Fact>
      )}
      {alert.kind === "workflow" && (
        <Fact label={phone ? "Automation" : "Workflow"}>
          {capabilities.manage ? (
            <Link className="underline underline-offset-4 link-target" to={settings}>
              {alert.workflow_name}
            </Link>
          ) : (
            alert.workflow_name
          )}
        </Fact>
      )}
      {usedIn.length > 0 && (
        <Fact label="Dashboards">
          {usedIn.map((dashboard, index) => (
            <span key={dashboard.uuid}>
              {index > 0 && ", "}
              <Link
                className="underline underline-offset-4 link-target"
                to={`/organizations/${org}/dashboards/${dashboard.uuid}`}
              >
                {dashboard.name}
              </Link>
            </span>
          ))}
        </Fact>
      )}
    </>
  );
  const activity = alert && (
    <Panel aria-labelledby="alert-timeline">
      <PanelHeader>
        <Heading id="alert-timeline" className="skin-label text-heading">
          Activity
        </Heading>
      </PanelHeader>
      <PanelContent className="flex flex-col gap-4">
      <RequestError error={comments.error ?? deliveries.error} />
      <ol className="flex flex-col gap-3 text-sm">
        {timeline.map((entry) => (
          <li
            key={entry.key}
            // Phones put the time above the entry, so large text still fits.
            className="grid grid-cols-[5.5rem_minmax(0,1fr)] gap-x-3 max-md:grid-cols-[minmax(0,1fr)]"
          >
            <time
              dateTime={entry.at}
              title={formatDateTime(entry.at)}
              className="text-xs leading-5 text-muted-foreground tabular-nums"
            >
              {clock(entry.at)}
            </time>
            <div className="min-w-0">
              <StatusMark tone={entry.tone} className="whitespace-normal">
                {entry.text}
              </StatusMark>
              {entry.detail && (
                <p className="mt-0.5 text-xs whitespace-pre-wrap break-words text-muted-foreground">
                  {entry.detail}
                </p>
              )}
            </div>
          </li>
        ))}
      </ol>
      {capabilities.manage && deliveries.data && !deliveries.data.data.length && (
        <p className="text-body text-muted-foreground">
          No email or push was requested for this alert.
        </p>
      )}
      <DevicePages
        meta={comments.data?.meta}
        label="Comments"
        onPage={setPage}
      />
    {capabilities.manage && (
      <form
        className="flex flex-col gap-3 border-t pt-4"
        onSubmit={(event) => {
          event.preventDefault();
          addComment.mutate();
        }}
      >
        <label htmlFor="alert-comment" className="sr-only">
          Add a comment
        </label>
        <Textarea
          id="alert-comment"
          required
          maxLength={5000}
          rows={2}
          placeholder="Add a comment for the team"
          disabled={addComment.isPending}
          value={comment.body}
          onChange={(event) =>
            onDraft({ alert: id, uuid: clientId(), body: event.target.value })
          }
        />
        <RequestError error={addComment.error} />
        <Button
          variant="outline"
          className="self-end"
          disabled={addComment.isPending || !comment.body.trim()}
        >
          {addComment.isPending ? "Adding…" : "Add comment"}
        </Button>
      </form>
    )}
      </PanelContent>
    </Panel>
  );
  const told = alert && capabilities.manage && (deliveries.data?.data.length ?? 0) > 0 && (
              // Who was told is in Activity; the table adds devices reached, attempts and Retry.
              <Collapsible
                open={deliveryOpen ?? (!phone || failedDelivery)}
                onOpenChange={setDeliveryOpen}
                className="flex flex-col gap-2 pt-2"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Heading id="alert-email" className="text-heading">
                    <CollapsibleTrigger asChild>
                      <Button
                        variant="link"
                        className="link-target group/delivery h-auto gap-1 p-0 text-heading text-foreground"
                      >
                        Delivery details
                        <ChevronDownIcon
                          aria-hidden="true"
                          className="transition-transform group-data-[state=open]/delivery:rotate-180"
                        />
                      </Button>
                    </CollapsibleTrigger>
                  </Heading>
                  {settings && (
                    <Link className="text-body underline underline-offset-4 link-target" to={settings}>
                      Notification settings
                    </Link>
                  )}
                </div>
                <CollapsibleContent>
                  <DataTable
                    id="alert-deliveries"
                    label="Deliveries"
                    noun={["delivery", "deliveries"]}
                    rows={deliveries.data!.data}
                    rowKey={(item) => item.uuid}
                    rowLabel={(item) => item.recipient_name}
                    columns={deliveryColumns(setRetry)}
                  />
                </CollapsibleContent>
              </Collapsible>
            );
  const mark = alert && severityOf(alert);
  const phoneBody = alert && (
    <>
      <div className="flex min-w-0 flex-col gap-1">
        <p className="flex flex-wrap items-center gap-x-2 text-body">
          <StatusMark tone={mark!.tone}>{severityOf({ ...alert, condition: "active" }).label}</StatusMark>
          <span className="text-muted-foreground tabular-nums">
            {[
              alert.stopped_reason
                ? "Stopped"
                : alert.condition === "active" && alert.activated_at
                  ? `Active for ${formatAge(alert.activated_at, now)}`
                  : alertDuration(alert),
              occurrence,
            ].join(" · ")}
          </span>
        </p>
        <h1 className="min-w-0 text-title break-words">{title}</h1>
      </div>
      {alert.kind === "workflow" ? (
        <TriggerSummary org={org} alert={alert} phone />
      ) : (
        <OfflineDetails alert={alert} Heading={Heading} />
      )}
      {stopped}
      <dl className="flex flex-col rounded-panel bg-card px-4 text-body shadow-panel">
        <Fact label={alert.kind === "workflow" || alert.subject.type === "device" ? "Device" : alert.subject.type === "gateway" ? "Gateway" : "Connection"}>
          {where}
        </Fact>
        {place && <Fact label="Place">{place}</Fact>}
        {capabilities.manage && <Fact label="Assigned to">{assignee}</Fact>}
        {facts}
      </dl>
      {assign.error && <RequestError error={assign.error} />}
      <SourceOccurrences alert={alert} search={search} Heading={Heading} />
      {activity}
      {told}
      {(mine || asks || alert.acknowledged_at) && (
        <div
          ref={keepToastsAbove}
          data-sticky-bar=""
          className="sticky bottom-0 z-10 -mx-4 mt-auto -mb-4 flex flex-col gap-2 border-t bg-background px-4 py-3"
        >
          <RequestError error={acknowledge.error} />
          <div className="flex flex-wrap items-center gap-2">
            {asks && (
              <Button
                variant="outline"
                className={mine ? "grow" : alert.acknowledged_at ? undefined : "w-full"}
                // Written, not sent: an answer costs money (FR-022).
                onClick={() => assistant.start({ text: "Why was this alert raised, and what should I check first?" })}
              >
                <SparklesIcon data-icon="inline-start" />
                Ask why
              </Button>
            )}
            {mine && (
              <Button className="grow-[2]" disabled={acknowledge.isPending} onClick={() => acknowledge.mutate()}>
                {acknowledge.isPending ? "Acknowledging…" : "Acknowledge alert"}
              </Button>
            )}
            {alert.acknowledged_at && (
              <p role="status" className="flex min-w-0 flex-1 basis-40 items-center gap-2 text-body">
                <CheckIcon aria-hidden="true" className="size-4 shrink-0 text-success" />
                <span className="min-w-0 break-words">
                  Acknowledged by {alert.acknowledged_by_name ?? "a former member"}, {clock(alert.acknowledged_at)}
                </span>
              </p>
            )}
          </div>
        </div>
      )}
    </>
  );
  const body = (
    <div className="flex min-w-0 flex-1 flex-col gap-(--panel-gap)">
      {missing && capabilities.view ? (
        <DeviceEmpty
          title="This alert isn't available"
          description="It may have been removed, or you may no longer have access to it."
        />
      ) : (
        <LoadError
          error={organization.error ?? query.error}
          what="this alert"
          onRetry={() =>
            organization.error ? organization.refetch() : query.refetch()
          }
          busy={organization.isFetching || query.isFetching}
        />
      )}
      {query.isPending && capabilities.view && !missing ? (
        <Skeleton className="h-48 w-full" />
      ) : null}
      {!organization.isPending && !capabilities.view ? (
        <DeviceEmpty
          title="Alert unavailable"
          description="You need device viewing access in this organization."
        />
      ) : null}
      {alert && phone ? (
        phoneBody
      ) : alert ? (
        <>
          <Panel className="flex-row flex-wrap items-center gap-x-4 gap-y-3 px-4 py-3">
            <div className="mr-auto flex min-w-0 flex-col gap-1">
              <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-body">
                {conditionMark(alert)}
                <span className="text-muted-foreground tabular-nums">
                  {[alertSpan(alert), occurrence].filter(Boolean).join(" · ")}
                </span>
              </p>
              <h2 className="min-w-0 text-title">{headline}</h2>
              <p className="text-body text-muted-foreground">
                {where}
                {place && ` · ${place}`}
              </p>
            </div>
            {capabilities.manage && assignee}
            {mine && (
              <Button
                disabled={acknowledge.isPending}
                onClick={() => acknowledge.mutate()}
              >
                {acknowledge.isPending ? "Acknowledging…" : "Acknowledge alert"}
              </Button>
            )}
          </Panel>
          <RequestError error={acknowledge.error ?? assign.error} />
          {stopped}
          {alert.kind === "workflow" ? (
            <TriggerSummary org={org} alert={alert} />
          ) : (
            <OfflineDetails alert={alert} Heading={Heading} />
          )}
          {/* Wide enough for two columns: the facts and repeats, then what happened and the team's comments. */}
          <div className="grid items-start gap-(--panel-gap) max-md:grid-cols-[minmax(0,1fr)] @3xl/record:grid-cols-2">
          <div className="flex min-w-0 flex-col gap-(--panel-gap)">
          <dl className="grid grid-cols-2 gap-(--panel-gap) text-body md:[&>:last-child:nth-child(odd)]:col-span-2 max-md:flex max-md:flex-col max-md:gap-0 max-md:rounded-panel max-md:bg-card max-md:px-4 max-md:shadow-panel">
            {facts}
          </dl>
          <SourceOccurrences alert={alert} search={search} Heading={Heading} />
          </div>
          {activity}
          </div>
          {told}
        </>
      ) : null}
      <Confirm
        open={Boolean(retry)}
        title={retry?.channel === "push" ? "Retry failed push?" : "Retry failed email?"}
        description={
          retry?.channel === "push"
            ? `Push again to ${retry.recipient_name}'s devices. Current access and push settings are checked again.`
            : `Retry delivery to ${retry?.recipient_name ?? "this recipient"}. A previous attempt may have reached the mail server, so another email could be received. Current access and notification preferences are checked again.`
        }
        action={retry?.channel === "push" ? "Retry push" : "Retry email"}
        destructive={false}
        onClose={() => setRetry(null)}
        onConfirm={async () => {
          if (!retry) return;
          try {
            await api.retryAlertDelivery(
              org,
              id,
              retry.uuid,
              retry.retry_generation,
            );
          } finally {
            await cache.invalidateQueries({
              queryKey: ["alert-deliveries", org, id],
            });
          }
        }}
      />
    </div>
  );
  return (
    <>
      {back && (
        <PageHeader
          title={title}
          // The alert's own title says it under its severity; without one, the header does.
          phoneTitle={!alert}
          back={{ to: back, label: "Alerts" }}
        />
      )}
      <section aria-label="Alert detail" className="flex min-w-0 flex-1 flex-col px-4 pt-1 pb-4 md:p-3">
        {body}
      </section>
    </>
  );
}
