import { useEffect, useState } from "react";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link, useSearchParams } from "react-router-dom";
import { RefreshCwIcon } from "lucide-react";
import type { NotificationEvent, NotificationEventSource } from "@iot-os/api-client";
import { Button } from "@iot-os/ui/components/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@iot-os/ui/components/card";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@iot-os/ui/components/sheet";
import { StatusMark } from "@iot-os/ui/components/status-mark";
import { DataFilterSheet, DataTable, ToolbarButton, type DataFilter } from "@iot-os/ui/components/data-table";
import { EmptyState } from "@iot-os/ui/components/empty-state";
import { PageHeader } from "@iot-os/ui/components/page-header";
import { PhoneList, usePhoneSearch } from "@iot-os/ui/components/phone-list";
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile";
import { formatDateTime } from "@iot-os/ui/lib/format";
import { api } from "../lib/api";
import { RequestError } from "../components/forms";
import { useDeviceOrganization } from "../devices/shared";
import { Inbox } from "./Inbox";
import { labels, tones } from "./EmailPreferences";
import { byDay, eventSourceLabel, eventSources, eventState } from "./model";

type NotificationEventSummary = Awaited<ReturnType<typeof api.notificationEvents>>["summary"];
const severities = ["critical", "warning", "info"] as const;

/** What the address narrows the event log to, the same on computers and phones. */
function useEventFilters(org: string, summary?: NotificationEventSummary) {
  const [params, setParams] = useSearchParams();
  const source = params.get("source") ?? "all";
  const severity = params.get("severity") ?? "all";
  const status = params.get("status") ?? "all";
  const search = params.get("search") ?? "";
  const query = new URLSearchParams({ organization: org });
  if (source !== "all") query.set("source", source);
  if (severity !== "all") query.set("severity", severity);
  if (status !== "all") query.set("status", status);
  if (search) query.set("search", search);
  function filter(values: Record<string, string>) {
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        for (const [key, value] of Object.entries(values))
          if (value && value !== "all") next.set(key, value);
          else next.delete(key);
        if (!("page" in values)) next.delete("page");
        return next;
      },
      { replace: true },
    );
  }
  // On phones, which have no figures over the list, each choice says how many need attention now.
  const active = (label: string, count: number | undefined) => (summary ? `${label} (${(count ?? 0).toLocaleString()} active)` : label);
  const filters: DataFilter<NotificationEvent>[] = [
    {
      id: "state",
      label: "State",
      options: [
        { value: "active", label: "Active" },
        { value: "cleared", label: "Cleared" },
      ],
      value: status === "all" ? [] : [status],
      onChange: (value) => filter({ status: value[0] ?? "" }),
    },
    {
      id: "type",
      label: "Type",
      options: (Object.keys(eventSources) as NotificationEventSource[]).map((key) => ({ value: key, label: active(eventSources[key], summary?.sources[key]) })),
      value: source === "all" ? [] : [source],
      onChange: (value) => filter({ source: value[0] ?? "" }),
    },
    {
      id: "severity",
      label: "Severity",
      options: severities.map((level) => ({ value: level, label: active(labels[level], summary?.[level]) })),
      value: severity === "all" ? [] : [severity],
      onChange: (value) => filter({ severity: value[0] ?? "" }),
    },
  ];
  return {
    params,
    query,
    search,
    filter,
    filters,
    filtered: source !== "all" || severity !== "all" || status !== "all" || Boolean(search),
    reset: () => filter({ source: "", severity: "", status: "", search: "" }),
  };
}

/** One event in full. */
function EventSheet({ event, onClose }: { event: NotificationEvent | null; onClose: () => void }) {
  return (
    <Sheet open={Boolean(event)} onOpenChange={(open) => !open && onClose()}>
      <SheetContent className="overflow-y-auto">
        <SheetHeader>
          <SheetTitle>{event?.title ?? "Event details"}</SheetTitle>
          <SheetDescription>{event && eventSourceLabel(event.source)}</SheetDescription>
        </SheetHeader>
        {event && (
          <div className="flex flex-col gap-4 p-4">
            <div className="flex flex-wrap items-center gap-3">
              <StatusMark tone={tones[event.severity]}>{labels[event.severity]}</StatusMark>
              <StatusMark tone={eventState(event) === "Active" ? tones[event.severity] : "muted"}>
                {eventState(event)}
              </StatusMark>
            </div>
            <p className="text-sm break-words whitespace-pre-wrap">{event.summary}</p>
            <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-sm">
              <dt className="text-muted-foreground">Occurred</dt>
              <dd>{formatDateTime(event.occurred_at)}</dd>
              <dt className="text-muted-foreground">Last seen</dt>
              <dd>{formatDateTime(event.last_seen_at)}</dd>
              <dt className="text-muted-foreground">Seen</dt>
              <dd>{event.occurrences} notification envelope(s)</dd>
              {event.environment && (
                <>
                  <dt className="text-muted-foreground">Environment</dt>
                  <dd>{event.environment}</dd>
                </>
              )}
              {event.service && (
                <>
                  <dt className="text-muted-foreground">Service</dt>
                  <dd>{event.service}</dd>
                </>
              )}
            </dl>
            {event.link && (
              <Button variant="outline" asChild>
                <Link to={event.link}>Open alert</Link>
              </Button>
            )}
          </div>
        )}
      </SheetContent>
    </Sheet>
  );
}

/** Workflow alert events of this organization plus service monitoring and watchdog events, newest first. */
export function EventLogPage() {
  return useIsMobile() ? <PhoneEventLog /> : <EventTable />;
}

function EventTable() {
  const { org } = useDeviceOrganization();
  const { params, query, search, filter, filters, filtered, reset } = useEventFilters(org);
  const [selected, setSelected] = useState<NotificationEvent | null>(null);
  const asked = `${query}&page=${params.get("page") ?? "1"}`;
  const events = useQuery({
    queryKey: ["notification-events", asked],
    queryFn: () => api.notificationEvents(asked),
    refetchInterval: 15000,
  });
  const summary = events.data?.summary;
  return (
    <Inbox tab="events">
      <div className="flex flex-col gap-6 p-4 md:p-(--page-gutter)">
        <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
          {severities.map((level) => (
            <Card key={level} size="sm">
              <CardHeader>
                <CardTitle>
                  <StatusMark tone={tones[level]}>Active {labels[level].toLowerCase()}</StatusMark>
                </CardTitle>
                <CardDescription>Needing attention now</CardDescription>
              </CardHeader>
              <CardContent>
                <Button
                  variant="link"
                  className="h-auto p-0 text-3xl font-semibold tabular-nums"
                  aria-label={`Show ${summary?.[level] ?? 0} active ${labels[level].toLowerCase()} events`}
                  disabled={!summary}
                  onClick={() => filter({ status: "active", severity: level })}
                >
                  {summary ? summary[level] : "—"}
                </Button>
              </CardContent>
            </Card>
          ))}
          <Card size="sm">
            <CardHeader>
              <CardTitle>Active by type</CardTitle>
              <CardDescription>Open events per source</CardDescription>
            </CardHeader>
            <CardContent>
              <ul className="flex flex-col gap-1">
                {(Object.keys(eventSources) as NotificationEventSource[]).map((key) => (
                  <li key={key} className="flex items-center justify-between gap-3">
                    <Button
                      variant="link"
                      className="h-auto p-0"
                      disabled={!summary}
                      onClick={() => filter({ status: "active", source: key })}
                    >
                      {eventSources[key]}
                    </Button>
                    <span className="font-semibold tabular-nums">{summary ? summary.sources[key] ?? 0 : "—"}</span>
                  </li>
                ))}
              </ul>
            </CardContent>
          </Card>
        </div>
        <DataTable
          id="event-log"
          label="Event log"
          noun={["event", "events"]}
          rows={events.data?.data}
          rowKey={(event) => event.uuid}
          columns={[
            {
              id: "event",
              header: "Event",
              mobile: "title",
              className: "max-w-md whitespace-normal",
              value: (event) => event.title,
              cell: (event) => (
                <>
                  <Button
                    variant="link"
                    className="relative z-10 h-auto max-w-full justify-start px-0 text-left font-medium whitespace-normal text-foreground"
                    onClick={() => setSelected(event)}
                  >
                    {event.title}
                  </Button>
                  <p className="truncate text-meta text-muted-foreground">{event.summary}</p>
                </>
              ),
            },
            {
              id: "type",
              header: "Type",
              value: (event) => eventSourceLabel(event.source),
              cell: (event) => (
                <>
                  {eventSourceLabel(event.source)}
                  <span className="block text-meta text-muted-foreground">{event.service ?? ""}</span>
                </>
              ),
            },
            {
              id: "severity",
              header: "Severity",
              mobile: "badge",
              value: (event) => labels[event.severity],
              cell: (event) => <StatusMark tone={tones[event.severity]}>{labels[event.severity]}</StatusMark>,
            },
            {
              id: "state",
              header: "State",
              value: (event) => eventState(event),
              cell: (event) => {
                const state = eventState(event);
                return <StatusMark tone={state === "Active" ? tones[event.severity] : "muted"}>{state}</StatusMark>;
              },
            },
            {
              id: "occurred",
              header: "Occurred",
              value: (event) => event.occurred_at,
              cell: (event) => <span className="text-meta tabular-nums">{formatDateTime(event.occurred_at)}</span>,
            },
            {
              id: "seen",
              header: "Seen",
              align: "end",
              value: (event) => event.occurrences,
              cell: (event) => <span className="tabular-nums">{event.occurrences}</span>,
            },
          ]}
          error={events.error ? <RequestError error={events.error} /> : undefined}
          search={{
            label: "Search events",
            placeholder: "Search events or services…",
            value: search,
            onChange: (value) => filter({ search: value }),
          }}
          filters={filters}
          toolbar={
            <ToolbarButton
              icon={<RefreshCwIcon />}
              label="Refresh"
              onClick={() => void events.refetch()}
              disabled={events.isFetching}
            />
          }
          filtered={filtered}
          onReset={reset}
          pagination={{
            page: Number(params.get("page") ?? 1),
            pageSize: 25,
            total: events.data?.meta.total ?? 0,
            pageCount: events.data?.meta.last_page,
            onPageChange: (value) => filter({ page: String(value) }),
          }}
          refreshSeconds={15}
          empty={
            <EmptyState
              inset
              title="No events yet"
              description="Alerts and their clears appear here even when all emails are off."
            />
          }
        />
      </div>
      <EventSheet event={selected} onClose={() => setSelected(null)} />
    </Inbox>
  );
}

/** The event log as a phone's page (spec 056): events by day, each opening in full. */
function PhoneEventLog() {
  const { org } = useDeviceOrganization();
  const [selected, setSelected] = useState<NotificationEvent | null>(null);
  const [counts, setCounts] = useState<NotificationEventSummary>();
  const { query, search, filter, filters, filtered, reset } = useEventFilters(org, counts);
  const asked = query.toString();
  const events = useInfiniteQuery({
    queryKey: ["notification-events", "phone", asked],
    queryFn: ({ pageParam }) => api.notificationEvents(`${asked}&page=${pageParam}`),
    initialPageParam: 1,
    getNextPageParam: ({ meta }) => (meta.current_page < meta.last_page ? meta.current_page + 1 : undefined),
    refetchInterval: (current) => 15000 * Math.max(1, current.state.data?.pages.length ?? 1),
  });
  const summary = events.data?.pages[0]?.summary;
  useEffect(() => {
    if (summary) setCounts(summary);
  }, [summary]);
  // A new event pushes the last one of a page into the next.
  const seen = new Set<string>();
  const rows = events.data?.pages.flatMap((page) => page.data).filter((event) => !seen.has(event.uuid) && seen.add(event.uuid));
  const days = rows && byDay(rows, (event) => event.occurred_at);
  const find = usePhoneSearch({
    label: "Search events",
    placeholder: "Events or services",
    value: search,
    onChange: (value) => filter({ search: value }),
  });
  return (
    <>
      <PageHeader
        title="Event log"
        back={{ to: `/organizations/${org}/alerts`, label: "Alerts" }}
        phoneTools={
          <>
            {find.button}
            <DataFilterSheet icon label="Events" filters={filters} onReset={reset} />
          </>
        }
      >
        {find.field}
      </PageHeader>
      <div className="flex min-w-0 flex-1 flex-col px-4 pt-1 pb-4">
        <PhoneList
          label="Event log"
          noun={["event", "events"]}
          filters={filters}
          filtered={filtered}
          onReset={reset}
          error={events.error && !rows ? <RequestError error={events.error} /> : undefined}
          sections={
            days
              ? days.map((day, index) => ({
                  id: day.title,
                  title: day.title,
                  rows: day.rows,
                  ...(index === days.length - 1 && {
                    hasMore: events.hasNextPage,
                    loadingMore: events.isFetchingNextPage,
                    onMore: () => void events.fetchNextPage(),
                  }),
                }))
              : [{ id: "loading", rows: undefined }]
          }
          rowKey={(event) => event.uuid}
          onOpen={setSelected}
          row={(event) => {
            const state = eventState(event);
            return {
              title: event.title,
              lead: (
                <StatusMark tone={state === "Active" ? tones[event.severity] : "muted"}>
                  <span className="sr-only">
                    {labels[event.severity]}, {state.toLowerCase()}
                  </span>
                </StatusMark>
              ),
              badge: event.occurrences > 1 && (
                <span className="text-meta text-muted-foreground tabular-nums">{event.occurrences.toLocaleString()} times</span>
              ),
              lines: [
                <span key="summary" className="line-clamp-2">{event.summary}</span>,
                [labels[event.severity], state, eventSourceLabel(event.source), event.service].filter(Boolean).join(" · "),
              ],
              end: (
                <time dateTime={event.occurred_at} className="pointer-events-none pr-1.5 text-meta text-muted-foreground tabular-nums">
                  {new Date(event.occurred_at).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" })}
                </time>
              ),
            };
          }}
          empty={<EmptyState inset title="No events yet" description="Alerts and their clears appear here even when all emails are off." />}
        />
      </div>
      <EventSheet event={selected} onClose={() => setSelected(null)} />
    </>
  );
}
