import { useMemo, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import type { WorkflowAlert } from "@iot-os/api-client";
import { EChart, timeSeriesOption, useChartTheme } from "@iot-os/charts";
import { RelativeTime } from "@iot-os/ui/components/freshness";
import { Panel, PanelContent } from "@iot-os/ui/components/panel";
import { Skeleton } from "@iot-os/ui/components/skeleton";
import { useNow } from "@iot-os/ui/hooks/use-now";
import { formatAge, formatDateTime, formatNumber } from "@iot-os/ui/lib/format";
import { cn } from "@iot-os/ui/lib/utils";
import { api } from "../lib/api";
import { devicePath } from "../devices/shared";
import { limitText, readingText, triggerLimit, triggerSentence } from "./model";
import { clock } from "./shared";

const HOUR = 3_600_000;
/** The chart starts before the alert so the crossing shows: half the episode again, 1 h to 24 h, 30 days in all. */
function chartWindow(alert: WorkflowAlert, now = Date.now()) {
  const activated = Date.parse(alert.activated_at ?? "") || now;
  const to = alert.cleared_at ? Date.parse(alert.cleared_at) + Math.min(HOUR, (now - activated) / 4) : now;
  const lead = Math.min(24 * HOUR, Math.max(HOUR, (to - activated) / 2));
  return { from: Math.max(activated - lead, to - 30 * 24 * HOUR), to: Math.min(to, now), activated };
}

/**
 * The reading an automation alert watches: its history around the episode, drawn with the limit
 * across it, and on phones the newest value. The alert keeps no value, so what it is now is
 * said as such, never as the value that raised it.
 */
function useTrigger(org: string, alert: WorkflowAlert, phone: boolean, /** The limit stands in words beside a small chart. */ small = false) {
  const now = useNow();
  const theme = useChartTheme();
  const reading = alert.trigger?.readings[0];
  const sentence = triggerSentence(alert.trigger);
  const limit = triggerLimit(alert.trigger);
  const history = useQuery({
    // One fetch per episode state; an active alert's window moves on with each refetch.
    queryKey: ["alert-trigger-history", org, alert.uuid, alert.cleared_at, reading?.parameter_uuid],
    queryFn: async ({ signal }) => {
      const window = chartWindow(alert);
      const series = await api.deviceHistory(
        org,
        reading!.device_uuid,
        {
          parameter_uuid: reading!.parameter_uuid,
          from: new Date(window.from).toISOString(),
          to: new Date(window.to).toISOString(),
          max_points: 300,
        },
        signal,
      );
      return { window, points: series.flatMap((item) => item.points) };
    },
    enabled: Boolean(reading),
    refetchInterval: alert.cleared_at ? false : 60_000,
  });
  // The same value the list's row shows: the chart's points may stand for several readings.
  const current = useQuery({
    queryKey: ["alert-readings", org, alert.uuid],
    queryFn: ({ signal }) => api.alertReadings(org, [alert.uuid], signal),
    enabled: phone && Boolean(reading) && !alert.cleared_at,
    refetchInterval: 15_000,
  });
  const newest = current.data?.data[0];
  const name = reading?.name ?? "Reading";
  const unit = reading?.unit ?? null;
  const points = useMemo(
    () =>
      (history.data?.points ?? [])
        .map((point) => ({
          time: Date.parse(point.at),
          value: typeof point.value === "number" ? point.value : null,
        }))
        .sort((a, b) => a.time - b.time),
    [history.data],
  );
  const window = history.data?.window;
  const option = useMemo(() => {
    if (!window) return null;
    const days = window.to - window.from > 36 * HOUR;
    return timeSeriesOption(theme, {
      from: window.from,
      to: window.to,
      lines: [{ key: "value", name, color: "var(--series-1)", points }],
      areas: [
        {
          from: window.activated,
          to: alert.cleared_at ? Date.parse(alert.cleared_at) : window.to,
          color: "var(--warning)",
        },
      ],
      thresholds:
        limit === null
          ? undefined
          : [{ value: limit, color: "var(--warning)", label: small ? undefined : `Limit ${formatNumber(limit)}${unit ? ` ${unit}` : ""}` }],
      steps: small ? 2 : undefined,
      formatTick: (time) =>
        new Date(time).toLocaleString(
          [],
          days
            ? { month: "short", day: "numeric" }
            : { hour: "2-digit", minute: "2-digit", hourCycle: "h23" },
        ),
      formatTime: (time) => formatDateTime(new Date(time).toISOString()),
      formatValue: (value) => `${formatNumber(value)}${unit ? ` ${unit}` : ""}`,
    });
  }, [theme, window, points, name, unit, limit, alert.cleared_at, small]);
  // Not findLast: the image build compiles without the ES2023 library the local toolchain picks up.
  const latest = [...points].reverse().find((point) => point.value !== null);
  const numeric = points.some((point) => point.value !== null);
  // Without one limit the platform gives no value of its own, and the chart's last point stands in.
  const watched = newest?.watched?.limit ? newest.watched : null;
  const value = watched
    ? readingText(newest!.reading, watched)
    : latest && !alert.cleared_at
      ? `${formatNumber(latest.value!)}${unit ? ` ${unit}` : ""}`
      : null;
  const at = watched ? (newest!.reading?.observed_at ?? newest!.reading?.received_at) : latest && new Date(latest.time).toISOString();
  return {
    reading,
    sentence,
    limit,
    name,
    unit,
    history,
    latest,
    value,
    /** The newest value is still being asked for. */
    asking: current.isLoading,
    stated: watched && limitText(watched),
    /** How old the value is, and whether it can be trusted. */
    age: (
      <>
        Latest {name}
        {at && `, ${formatAge(at, now)} ago`}
        {watched && newest?.reading?.quality === "stale" && <span className="text-warning"> · stale</span>}
        {watched && newest?.reading?.uncertain && <span className="text-warning"> · uncertain</span>}
      </>
    ),
    /** Undefined until the history is there, null when it has nothing to draw. */
    chart: history.isPending
      ? undefined
      : option && numeric
        ? (className: string) => (
            <EChart
              option={option}
              label={`${name}: ${unit ?? "values"} around this alert${limit === null ? "" : `, with its limit of ${formatNumber(limit)}`}`}
              className={className}
            />
          )
        : null,
  };
}

/** What raised an automation alert: a sentence from the execution's definition, and the reading it watches. */
export function TriggerSummary({ org, alert, phone = false }: { org: string; alert: WorkflowAlert; /** The value first and large, then the chart, then the sentence (spec 056). */ phone?: boolean }) {
  const { reading, sentence, name, unit, history, latest, value, stated, age, chart } = useTrigger(org, alert, phone);
  if (!sentence && !reading) return null;
  const missing = history.error ? "The readings could not be loaded." : "No readings are stored for this time.";
  if (phone) {
    return (
      <Panel aria-label="What happened">
        <PanelContent className="flex flex-col gap-3">
          {alert.cleared_at ? (
            <p className="text-heading">
              Cleared at {clock(alert.cleared_at)}
              {alert.activated_at && `, after ${formatAge(alert.activated_at, Date.parse(alert.cleared_at))}`}.
            </p>
          ) : (
            reading &&
            value && (
              <div>
                <p className="flex flex-wrap items-baseline gap-x-2">
                  <span className="text-3xl font-semibold tracking-tight tabular-nums">{value}</span>
                  {stated && <span className="text-body text-muted-foreground">{stated}</span>}
                </p>
                {/* The alert keeps no value: this is not the one that raised it. */}
                <p className="text-body text-muted-foreground">{age}</p>
              </div>
            )
          )}
          {reading && (chart === undefined ? <Skeleton className="h-44 w-full" /> : (chart?.("h-44 w-full") ?? <p className="text-body text-muted-foreground">{missing}</p>))}
          {sentence && <p>{sentence}</p>}
          {alert.trigger && alert.trigger.readings.length > 1 && !alert.trigger.condition && (
            <p className="text-body text-muted-foreground">
              Showing {name}, the first of {alert.trigger.readings.length} readings.
            </p>
          )}
        </PanelContent>
      </Panel>
    );
  }
  return (
    <Panel aria-label="What happened">
      <PanelContent className="flex flex-col gap-3">
        {sentence && <p className="text-heading font-normal">{sentence}</p>}
        {reading && (chart === undefined ? <Skeleton className="h-48 w-full" /> : (chart?.("h-48 w-full") ?? <p className="text-body text-muted-foreground">{missing}</p>))}
        {reading && (
          <p className="flex flex-wrap items-center gap-x-4 gap-y-1 text-body text-muted-foreground">
            {latest && (
              <span>
                {/* A cleared alert's chart ends with the episode, so its last point is not the newest reading. */}
                {alert.cleared_at ? "Last reading shown" : "Latest reading"}{" "}
                <span className="text-foreground tabular-nums">
                  {formatNumber(latest.value!)}
                  {unit ? ` ${unit}` : ""}
                </span>
                , <RelativeTime at={new Date(latest.time).toISOString()} never={null} />
              </span>
            )}
            {alert.trigger && alert.trigger.readings.length > 1 && !alert.trigger.condition && (
              <span>Showing {name}, the first of {alert.trigger.readings.length} readings.</span>
            )}
            <Link
              className="ml-auto underline underline-offset-4 link-target"
              to={devicePath(org, reading.device_uuid)}
            >
              Open the device
            </Link>
          </p>
        )}
      </PanelContent>
    </Panel>
  );
}

/** As high as the value and the chart that follow, so the buttons under them stay put. */
export const GlanceSkeleton = () => (
  <>
    <Skeleton className="h-5 w-2/5" />
    <Skeleton className="h-5 w-3/5" />
    <Skeleton className="h-32 w-full" />
  </>
);

/**
 * The same at a glance, for the first alert on a phone's Home (spec 056, FR-010): the newest
 * value beside the title, the limit and the chart when one reading is watched against one
 * limit, and otherwise only the sentence.
 */
export function TriggerGlance({ org, alert, title, tone }: { org: string; alert: WorkflowAlert; title: ReactNode; /** The value's colour. */ tone: string }) {
  const { sentence, limit, value, asking, stated, age, chart } = useTrigger(org, alert, true, true);
  if (limit === null || alert.trigger?.readings.length !== 1)
    return (
      <>
        {title}
        <p>{sentence ?? "An automation raised it."}</p>
      </>
    );
  if (asking)
    return (
      <>
        {title}
        <GlanceSkeleton />
      </>
    );
  return (
    <>
      <div className="flex flex-wrap items-end justify-between gap-x-3">
        <div className="min-w-0 flex-1 basis-40">
          {title}
          <p className="text-body text-muted-foreground first-letter:uppercase">{stated ?? sentence}</p>
        </div>
        {value && <p className={cn("text-3xl font-semibold tracking-tight tabular-nums", tone)}>{value}</p>}
      </div>
      <p className="text-body text-muted-foreground">{value ? age : "No valid reading now"}</p>
      {chart === undefined ? <Skeleton className="h-32 w-full" /> : chart?.("h-32 w-full")}
    </>
  );
}
