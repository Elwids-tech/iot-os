import type { Alert, AlertReading } from "@iot-os/api-client";
import { Button } from "@iot-os/ui/components/button";
import type { PhoneRow } from "@iot-os/ui/components/phone-list";
import { Skeleton } from "@iot-os/ui/components/skeleton";
import { StatusMark, type StatusTone } from "@iot-os/ui/components/status-mark";
import { formatAge } from "@iot-os/ui/lib/format";
import { CheckIcon, LoaderCircleIcon } from "lucide-react";
import { alertCondition, alertTitle, kindLabel, limitText, readingText, waiting, type AlertRow } from "./model";
import { clock, plural } from "./shared";

const severities: Record<Alert["severity"], { tone: StatusTone; label: string }> = {
  critical: { tone: "critical", label: "Critical" },
  warning: { tone: "warning", label: "Warning" },
  info: { tone: "info", label: "Info" },
};
/** An active alert by its severity; one that ended is quiet. */
export const severityOf = (alert: Alert) =>
  alert.condition === "active"
    ? severities[alert.severity]
    : { tone: "muted" as StatusTone, label: alertCondition(alert) === "stopped" ? "Stopped" : "Cleared" };

/** What the page knows about readings: not asked yet, cannot be read now, or each alert's. */
export type KnownReadings = { state: "asking" | "unavailable" | "known"; of: Map<string, AlertReading> };

/** Why, in one line: the newest value and the limit, when it was last heard, or else the kind. */
function Why({ alert, readings, now }: { alert: Alert; readings: KnownReadings; now: number }) {
  if (alert.condition !== "active") {
    const ended = alertCondition(alert) === "stopped" ? "Stopped" : "Cleared";
    return alert.cleared_at && alert.activated_at
      ? `${ended} after ${formatAge(alert.activated_at, Date.parse(alert.cleared_at))}`
      : ended;
  }
  if (alert.kind === "override_unreleased") return "Still out of automatic";
  if (alert.kind !== "workflow") {
    const heard = alert.last_seen_at ? `last heard ${clock(alert.last_seen_at)}` : "never heard from";
    return alert.kind === "device_offline" || !alert.devices_total
      ? heard.charAt(0).toUpperCase() + heard.slice(1)
      : `${plural(alert.devices_total, "device")} behind it, ${heard}`;
  }
  if (readings.state === "asking") return <Skeleton className="my-0.5 inline-block h-4 w-32 align-middle" />;
  const known = readings.of.get(alert.uuid);
  const limit = known?.watched && limitText(known.watched);
  if (!known?.watched || !limit) return kindLabel(alert.kind);
  // Nobody knows the value now, which is not the same as there being none.
  if (readings.state === "unavailable") return limit.charAt(0).toUpperCase() + limit.slice(1);
  const { reading } = known;
  const value = readingText(reading, known.watched);
  const at = reading?.observed_at ?? reading?.received_at;
  if (!value) return `${reading ? "No valid reading" : "No readings yet"}, ${limit}`;
  return (
    <>
      <span className="tabular-nums">{value}</span>, {limit}
      {at && (
        <span className={reading!.quality === "stale" ? "text-warning" : "text-muted-foreground"}> · {formatAge(at, now)} ago</span>
      )}
      {reading!.uncertain && <span className="text-warning"> · uncertain</span>}
    </>
  );
}

/** Where, since when and with whom: "Cold store · 19 min · with you". */
export const alertWhere = (alert: Alert, now: number, me?: number) =>
  [
    alert.place?.name ?? alert.site?.name,
    alert.activated_at && (alert.condition === "active" ? formatAge(alert.activated_at, now) : clock(alert.activated_at)),
    alert.assignee && `with ${alert.assignee.id === me ? "you" : alert.assignee.name}`,
  ]
    .filter(Boolean)
    .join(" · ");

/** One alert, or one source with its repeats, as a phone's list says it (spec 056, FR-015). */
export function alertPhoneRow(
  row: AlertRow,
  {
    readings,
    now,
    me,
    may,
    busy,
    problem,
    onAcknowledge,
  }: {
    readings: KnownReadings;
    now: number;
    me?: number;
    /** Whether this person may acknowledge it. */
    may: boolean;
    busy: boolean;
    problem?: string;
    onAcknowledge: () => void;
  },
): PhoneRow {
  const { alert, source } = row;
  const title = alertTitle(alert);
  const open = waiting(row);
  const severity = severityOf(alert);
  const where = [
    // Colour alone never says it.
    alert.condition === "active" && alert.severity === "critical" && "Critical",
    alertWhere(alert, now, me),
  ].filter(Boolean);
  const repeats = source ? source.occurrences : 1;
  const name = open > 1 ? `Acknowledge ${plural(open, "alert")} of ${title}` : `Acknowledge ${title}`;
  return {
    title,
    lead: (
      <StatusMark tone={severity.tone}>
        <span className="sr-only">{severity.label}</span>
      </StatusMark>
    ),
    badge: repeats > 1 && (
      <span className="rounded-sm bg-foreground/10 px-1.5 text-micro leading-4.5 font-semibold whitespace-nowrap tabular-nums">
        {repeats.toLocaleString()} times
      </span>
    ),
    lines: [<Why key="why" alert={alert} readings={readings} now={now} />, where.join(" · ")],
    problem,
    end: open ? (
      may && (
        <Button variant="outline" size="icon" aria-label={busy ? `Acknowledging ${title}` : name} aria-disabled={busy} onClick={() => !busy && onAcknowledge()}>
          {busy ? <LoaderCircleIcon className="animate-spin" /> : <CheckIcon />}
        </Button>
      )
    ) : (
      <span role="img" aria-label="Acknowledged" className="grid size-9 place-items-center text-muted-foreground">
        <CheckIcon className="size-4" />
      </span>
    ),
  };
}
