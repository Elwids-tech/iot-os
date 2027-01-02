/**
 * How the service worker shows a push (spec 033, contracts/push-payload.md; version 2,
 * spec 053). Pure, so Vitest renders every case of `contracts/push/` through it.
 *
 * A push carries names and a link only. Anything this version does not understand shows
 * a generic notification that opens the app, so an older worker never stays silent.
 */
export type AlertPush = {
  v: 1 | 2
  /** `escalated`, of version 2: nobody has answered the alert. */
  kind: "activated" | "cleared" | "escalated" | "summary" | "test"
  organization: { uuid: string; name: string } | null
  alert: { uuid: string; severity: "critical" | "warning" | "info"; automation: string; device: string | null } | null
  occurred_at: string
  /** Version 2: who is told next, and when, unless somebody acknowledges the alert. */
  next?: { name: string; at: string } | null
  count: number | null
  url: string
}

export type ShownNotification = {
  title: string
  options: {
    body: string
    tag: string
    icon: string
    badge: string
    data: { url: string }
    /** Whether it sounds again when it replaces one about the same alert. */
    renotify: boolean
  }
}

const ICON = "/pwa-192x192.png"
const BADGE = "/pwa-64x64.png"
const severities = { critical: "Critical", warning: "Warning", info: "Info" } as const

/** The only places a notification may open: the portal's own pages. */
export function safePath(url: unknown): string {
  return typeof url === "string" && /^\/(organizations|settings)\//.test(url) && !url.startsWith("//") ? url : "/"
}

const text = (value: unknown) => (typeof value === "string" ? value : "")
const record = (value: unknown) => (value && typeof value === "object" ? (value as Record<string, unknown>) : null)

/** Hours and minutes in the phone's own zone and locale, with the date when it is not today. */
export function shortTime(at: string, now: Date, locale?: string, timeZone?: string): string {
  const when = new Date(at)
  if (Number.isNaN(when.getTime())) return ""
  const day = (date: Date) => new Intl.DateTimeFormat("en-CA", { timeZone, year: "numeric", month: "2-digit", day: "2-digit" }).format(date)
  const sameDay = day(when) === day(now)
  return new Intl.DateTimeFormat(locale, {
    timeZone,
    hour: "numeric",
    minute: "2-digit",
    ...(sameDay ? {} : { day: "numeric", month: "short" }),
  }).format(when)
}

/** How long an alert has waited: "25 min", "2 h 5 min". A minute at least. */
function waited(at: string, now: Date): string {
  const minutes = Math.max(1, Math.floor((now.getTime() - new Date(at).getTime()) / 60_000))
  if (Number.isNaN(minutes)) return ""
  if (minutes < 60) return `${minutes} min`
  return [`${Math.floor(minutes / 60)} h`, minutes % 60 && `${minutes % 60} min`].filter(Boolean).join(" ")
}

const shown = (title: string, body: string, tag: string, url: string, renotify = false): ShownNotification => ({
  title,
  options: { body, tag, icon: ICON, badge: BADGE, data: { url: safePath(url) }, renotify },
})

export const fallbackNotification = (): ShownNotification => shown("New alerts", "Open the app to see them.", "unknown", "/")

export function toNotification(payload: unknown, now: Date, locale?: string, timeZone?: string): ShownNotification {
  const push = record(payload)
  if (!push || (push.v !== 1 && push.v !== 2)) return fallbackNotification()
  const organization = record(push.organization)
  const alert = record(push.alert)
  const at = shortTime(text(push.occurred_at), now, locale, timeZone)
  const url = text(push.url)
  switch (push.kind) {
    case "activated":
    case "cleared": {
      if (!alert || !organization) return fallbackNotification()
      const severity = severities[alert.severity as keyof typeof severities] ?? "Alert"
      const cleared = push.kind === "cleared"
      const device = text(alert.device)
      const body = [device, `${cleared ? "Cleared" : "Activated"} ${at}`.trim(), text(organization.name)].filter(Boolean).join(" · ")
      return shown(`${cleared ? "Cleared" : severity} · ${text(alert.automation)}`, body, `alert-${text(alert.uuid)}`, url)
    }
    case "escalated": {
      if (push.v !== 2 || !alert || !organization) return fallbackNotification()
      const next = record(push.next)
      const time = next && shortTime(text(next.at), now, locale, timeZone)
      const wait = waited(text(push.occurred_at), now)
      return shown(
        `Nobody has answered: ${text(alert.automation)}`,
        [
          [text(alert.device), wait && `${wait} without an answer`, text(organization.name)].filter(Boolean).join(" · "),
          next ? `${text(next.name)} is told${time ? ` at ${time}` : ""} unless somebody acknowledges it.` : "Nobody else will be told.",
        ].join("\n"),
        `alert-${text(alert.uuid)}`,
        url,
        // It may replace the alert's own notification, already silent on the phone.
        true,
      )
    }
    case "summary": {
      if (!organization) return fallbackNotification()
      const count = Math.max(1, Math.trunc(Number(push.count) || 1))
      return shown(
        count === 1 ? "1 more alert" : `${count} more alerts`,
        [text(organization.name), at && `since ${at}`].filter(Boolean).join(" · "),
        `summary-${text(organization.uuid)}`,
        url,
      )
    }
    case "test":
      return shown("Push is on", "This device will get your alerts.", "test", url)
    default:
      return fallbackNotification()
  }
}
