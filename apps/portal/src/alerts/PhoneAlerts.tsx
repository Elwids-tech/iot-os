import { useMemo, useRef, useState } from "react";
import { keepPreviousData, useInfiniteQuery, useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { Button } from "@iot-os/ui/components/button";
import { DataFilterSheet } from "@iot-os/ui/components/data-table";
import { EmptyState } from "@iot-os/ui/components/empty-state";
import { PageHeader } from "@iot-os/ui/components/page-header";
import { PhoneList, PhoneSelectBar, usePhoneSearch, type PhoneSection } from "@iot-os/ui/components/phone-list";
import { useNow } from "@iot-os/ui/hooks/use-now";
import { useUrlState } from "@iot-os/ui/hooks/use-url-state";
import { ArrowDownIcon, ArrowUpIcon, BellIcon, BellRingIcon, CheckIcon, InboxIcon, ListChecksIcon, ScrollTextIcon } from "lucide-react";
import { toast } from "sonner";
import { usePageContext } from "../assistant/pageContext";
import { Confirm, errorMessage, RequestError } from "../components/forms";
import { ActiveMutes } from "../connectivity/Mutes";
import { DeviceEmpty, useDeviceOrganization } from "../devices/shared";
import { api } from "../lib/api";
import { alertPhoneRow, type KnownReadings } from "./AlertRow";
import { useAlertBell } from "./bell/AlertBellProvider";
import { useAlertFilters } from "./filters";
import {
  alertFilterKeys,
  alertQuery,
  alertTitle,
  mayAcknowledgeRow,
  sourceKey,
  viewOf,
  viewParams,
  waiting,
  withView,
  type AlertRow,
  type AlertsView,
} from "./model";
import { notificationsPath } from "./NotificationSettings";
import { acknowledgeListed, plural, refreshAlerts, rowAlerts } from "./shared";

const PAGE = 25;
/** A count this old may be wrong, so the view waits for a new one. */
const FRESH = 15_000;

/** The pages of one section: sources or alerts of `query`, asked for again while shown. */
function useSection(org: string, query: string | null, grouped: boolean) {
  const pages = useInfiniteQuery({
    queryKey: ["alerts", org, "phone", grouped, query],
    queryFn: async ({ pageParam, signal }) => {
      const asked = `${query}&per_page=${PAGE}&page=${pageParam}`;
      if (!grouped) {
        const page = await api.alerts(org, asked);
        return { rows: page.data.map((alert): AlertRow => ({ key: alert.uuid, alert, source: null })), meta: page.meta };
      }
      const page = await api.alertSources(org, asked, signal);
      return { rows: page.data.map((source): AlertRow => ({ key: sourceKey(source), alert: source.latest, source })), meta: page.meta };
    },
    initialPageParam: 1,
    getNextPageParam: ({ meta }) => (meta.current_page < meta.last_page ? meta.current_page + 1 : undefined),
    enabled: query !== null,
    // Every loaded page is asked for again, so a long list is asked for less often.
    refetchInterval: (current) => 5000 * Math.max(1, current.state.data?.pages.length ?? 1),
  });
  const rows = useMemo(() => {
    // A new alert pushes the last row of a page into the next one.
    const seen = new Set<string>();
    return pages.data?.pages.flatMap((page) => page.rows).filter((row) => !seen.has(row.key) && seen.add(row.key));
  }, [pages.data]);
  return { pages, rows, total: pages.data?.pages.at(-1)?.meta.total ?? 0 };
}

/** What the rows' automations watch and its value now, asked for after the list (FR-040). */
function useAlertReadings(org: string, rows: AlertRow[]): KnownReadings {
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

/** Alerts at phone width (spec 056, US2): what waits for this person first, each row saying why. */
export function PhoneAlerts() {
  const { org, capabilities, query: organization } = useDeviceOrganization();
  const cache = useQueryClient();
  const bell = useAlertBell();
  const now = useNow();
  const url = useUrlState();
  const me = bell?.userId;
  const list = `/organizations/${org}/alerts`;
  const ready = capabilities.view && me !== undefined;

  const grouped = url.params.get("view") !== "individual";
  // The counts beside the views, by the same filters as the rows, and like them: repeats count once.
  const countOf = (view: AlertsView) => {
    const query = alertQuery(withView(url.params, view), me);
    for (const key of ["page", "per_page", "sort"]) query.delete(key);
    return `${query}&per_page=1`;
  };
  const views = [
    { value: "mine", label: "For you" },
    { value: "active", label: "All active" },
    { value: "cleared", label: "Cleared" },
  ] as const;
  const counts = useQueries({
    queries: views.map(({ value }) => countOf(value)).map((query) => ({
      queryKey: ["alerts", org, "count", grouped, query],
      queryFn: async ({ signal }: { signal: AbortSignal }) =>
        (grouped ? await api.alertSources(org, query, signal) : await api.alerts(org, query)).meta.total,
      enabled: ready,
      refetchInterval: 10_000,
      placeholderData: keepPreviousData,
    })),
  });

  // An address that names no view opens For you when that has an active alert. It is decided
  // once: a list that empties, or fills, does not change under the person's finger.
  const named = viewOf(url.params);
  const landed = useRef<{ org: string; view: AlertsView } | null>(null);
  if (landed.current?.org !== org) landed.current = null;
  if (!named && !landed.current) {
    const mine = counts[0];
    if (bell?.summary?.waiting) landed.current = { org, view: "mine" };
    else if (mine.data !== undefined && !mine.isPlaceholderData && Date.now() - mine.dataUpdatedAt < FRESH)
      landed.current = { org, view: mine.data ? "mine" : "active" };
    else if (mine.isError) landed.current = { org, view: "active" };
  }
  const view = named ?? landed.current?.view ?? null;
  // Narrowing keeps the view that shows, which a filter alone would not name.
  const set = (values: Parameters<typeof url.set>[0]) =>
    url.set({ ...(!named && view && viewParams(view)), ...values });
  const params = useMemo(() => withView(url.params, view ?? "active"), [url.params, view]);
  const reset = () => set(Object.fromEntries(alertFilterKeys.map((key) => [key, null])));

  const query = alertQuery(params, me);
  for (const key of ["page", "per_page"]) query.delete(key);
  const acknowledged = query.get("acknowledged");
  const split = view === "mine" || view === "active";
  const part = (value: string) => {
    const asked = new URLSearchParams(query);
    asked.set("acknowledged", value);
    return asked.toString();
  };
  const first = useSection(org, ready && view && !(split && acknowledged === "1") ? (split ? part("0") : query.toString()) : null, grouped);
  const second = useSection(org, ready && split && acknowledged !== "0" ? part("1") : null, grouped);
  const rows = useMemo(() => [...(first.rows ?? []), ...(second.rows ?? [])], [first.rows, second.rows]);
  const readings = useAlertReadings(org, rows);
  const { filters, context } = useAlertFilters({ org, params, set, enabled: ready, rows, phone: true });

  const [busy, setBusy] = useState<string[]>([]);
  const [problems, setProblems] = useState<Record<string, string>>({});
  /** One row's alerts. It moves when the API has answered, and says so when it refused (SC-007). */
  async function acknowledgeRow(row: AlertRow) {
    setBusy((keys) => [...keys, row.key]);
    setProblems(({ [row.key]: _, ...others }) => others);
    try {
      const total = await acknowledgeListed(org, await rowAlerts(org, row, query));
      toast.success(total > 1 ? `Acknowledged ${plural(total, "alert")}.` : `Acknowledged ${alertTitle(row.alert)}.`);
      await refreshAlerts(cache, org);
    } catch (error) {
      setProblems((current) => ({ ...current, [row.key]: `Not acknowledged. ${errorMessage(error)}` }));
      void refreshAlerts(cache, org);
    } finally {
      setBusy((keys) => keys.filter((key) => key !== row.key));
    }
  }

  // Selecting belongs to one list: another view or filter starts over.
  const listKey = `${grouped}:${query}`;
  const [picking, setPicking] = useState<{ list: string; keys: string[] } | null>(null);
  const selecting = picking?.list === listKey;
  const may = (row: AlertRow) => mayAcknowledgeRow(row, capabilities, view === "mine");
  const chosen = selecting ? rows.filter((row) => picking.keys.includes(row.key) && may(row)) : [];
  const pick = (keys: string[]) => setPicking({ list: listKey, keys });
  const pending = chosen.reduce((total, row) => total + waiting(row), 0);
  const [confirm, setConfirm] = useState(false);
  const acknowledge = useMutation({
    mutationFn: async () => {
      const uuids: string[] = [];
      for (const row of chosen) uuids.push(...(await rowAlerts(org, row, query)));
      return acknowledgeListed(org, [...new Set(uuids)]);
    },
    onSuccess: (total) => {
      setPicking(null);
      toast.success(`Acknowledged ${plural(total, "alert")}.`);
    },
    onSettled: () => void refreshAlerts(cache, org),
  });

  usePageContext({
    item: null,
    selected: chosen.map(({ alert }) => ({ kind: "alert" as const, uuid: alert.uuid, name: alertTitle(alert) })),
    filters: context,
  });

  const search = usePhoneSearch({
    label: "Search alerts",
    placeholder: "Alerts, devices or places",
    value: url.params.get("search") ?? "",
    onChange: (value) => set({ search: value }),
  });
  const oldest = params.get("sort") === "activated";
  const more = [
    <Button key="told" asChild variant="ghost" size="sm">
      <Link to={`${list}/told`}>
        <InboxIcon data-icon="inline-start" />
        What I was told
      </Link>
    </Button>,
    <Button key="events" asChild variant="ghost" size="sm">
      <Link to={`${list}/events`}>
        <ScrollTextIcon data-icon="inline-start" />
        Event log
      </Link>
    </Button>,
    (capabilities.manage || rows.some(may)) && (
      <Button key="select" variant="ghost" size="sm" disabled={!rows.some(may)} onClick={() => pick([])}>
        <ListChecksIcon data-icon="inline-start" />
        Select
      </Button>
    ),
    <Button key="sort" variant="ghost" size="sm" onClick={() => set({ sort: oldest ? null : "activated" })}>
      {oldest ? <ArrowDownIcon data-icon="inline-start" /> : <ArrowUpIcon data-icon="inline-start" />}
      {oldest ? "Show newest first" : "Show oldest first"}
    </Button>,
    capabilities.manage && (
      <Button key="settings" asChild variant="ghost" size="sm">
        <Link to={notificationsPath(org)}>
          <BellRingIcon data-icon="inline-start" />
          Notification settings
        </Link>
      </Button>
    ),
  ];

  if (!organization.isPending && !capabilities.view)
    return (
      <>
        <PageHeader title="Alerts" />
        <div className="p-4">
          <DeviceEmpty title="Alerts unavailable" description="You need device viewing access in this organization." />
        </div>
      </>
    );

  const section = (id: string, title: string | undefined, { pages, rows: shown }: typeof first): PhoneSection<AlertRow> => ({
    id,
    title,
    rows: shown,
    error: pages.isError && !shown ? <RequestError error={pages.error} /> : undefined,
    hasMore: pages.hasNextPage,
    loadingMore: pages.isFetchingNextPage,
    onMore: () => void pages.fetchNextPage(),
  });
  const sections = split
    ? [
        ...(acknowledged === "1" ? [] : [section("waiting", first.rows && `${first.total.toLocaleString()} not acknowledged`, first)]),
        ...(acknowledged === "0" || (!first.rows && !first.pages.isError && acknowledged !== "1")
          ? []
          : [section("acknowledged", second.rows && `${second.total.toLocaleString()} acknowledged, still active`, second)]),
      ]
    : [section("all", first.rows && (view === "cleared" ? `${first.total.toLocaleString()} cleared` : plural(first.total, "alert")), first)];
  const active = counts[1].data;
  const selectable = rows.filter(may);

  return (
    <>
      {selecting ? (
        <PhoneSelectBar count={chosen.length} onStop={() => setPicking(null)}>
          <Button variant="ghost" size="sm" onClick={() => pick(chosen.length < selectable.length ? selectable.map((row) => row.key) : [])}>
            {chosen.length < selectable.length ? `Select all ${selectable.length.toLocaleString()}` : "Clear"}
          </Button>
        </PhoneSelectBar>
      ) : (
        <PageHeader
          title="Alerts"
          phoneTools={
            <>
              {search.button}
              <DataFilterSheet icon label="Alerts" filters={filters} onReset={reset} />
            </>
          }
          actions={more}
        >
          {search.field}
        </PageHeader>
      )}
      <div className="flex min-w-0 flex-1 flex-col px-4 pt-1 pb-4">
        <PhoneList
          label="Alerts"
          noun={["alert", "alerts"]}
          views={{
            label: "Alerts to show",
            // Active and cleared together is a choice in the filters, and none of these.
            value: view === "all" ? "" : (view ?? ""),
            options: views.map((option, index) => ({ ...option, count: counts[index].data })),
            onChange: (value) => url.set(viewParams(value as AlertsView)),
          }}
          filters={filters}
          filtered={alertFilterKeys.some((key) => key !== "view" && params.has(key))}
          onReset={reset}
          notice={readings.state === "unavailable" && "Readings cannot be read right now. The alerts themselves are up to date."}
          error={organization.error ? <RequestError error={organization.error} /> : undefined}
          sections={sections}
          rowKey={(row) => row.key}
          rowHref={({ alert }) => `${list}/${alert.uuid}${url.params.size ? `?${url.params}` : ""}`}
          row={(row) =>
            alertPhoneRow(row, {
              readings,
              now,
              me,
              may: may(row),
              busy: busy.includes(row.key),
              problem: problems[row.key],
              onAcknowledge: () => void acknowledgeRow(row),
            })
          }
          selecting={selecting}
          selection={{ value: chosen.map((row) => row.key), onChange: pick }}
          canSelect={(row) => may(row) && !acknowledge.isPending}
          action={
            chosen.length > 0 && (
              <Button disabled={acknowledge.isPending} onClick={() => (pending > 1 ? setConfirm(true) : acknowledge.mutate())}>
                <CheckIcon data-icon="inline-start" />
                {acknowledge.isPending ? "Acknowledging…" : `Acknowledge ${plural(pending, "alert")}`}
              </Button>
            )
          }
          empty={
            view === "mine" ? (
              <EmptyState
                inset
                icon={<BellIcon />}
                title="Nothing waits for you"
                description={`Alerts assigned to you or sent to you stay here until they clear.${active ? ` The organization has ${plural(active, "active alert")}.` : ""}`}
                action={
                  <Button variant="outline" size="sm" onClick={() => url.set(viewParams("active"))}>
                    See all active
                  </Button>
                }
              />
            ) : view === "cleared" ? (
              <EmptyState inset icon={<BellIcon />} title="No cleared alerts" description="Alerts appear here once their condition clears." />
            ) : view === "all" ? (
              <EmptyState inset icon={<BellIcon />} title="No alerts yet" description="Alerts appear when an active workflow's condition changes or a device goes offline." />
            ) : (
              <EmptyState inset icon={<BellIcon />} title="No active alerts" description="Nothing needs attention right now. Cleared alerts stay under Cleared." />
            )
          }
        >
          {!confirm && acknowledge.error && <RequestError error={acknowledge.error} />}
          <ActiveMutes org={org} canManage={capabilities.manage} />
        </PhoneList>
      </div>
      <Confirm
        open={confirm}
        title={`Acknowledge ${plural(pending, "alert")}?`}
        description="This records that you have seen the selected alerts; it does not clear active conditions."
        action="Acknowledge"
        destructive={false}
        onClose={() => setConfirm(false)}
        onConfirm={() => acknowledge.mutateAsync()}
      />
    </>
  );
}
