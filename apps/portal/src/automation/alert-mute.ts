/** How long a mute lasts, as the node's menu offers it; none lasts until somebody unmutes. */
export const muteTimes: { label: string; minutes?: number }[] = [
  { label: "For 1 hour", minutes: 60 },
  { label: "For 8 hours", minutes: 480 },
  { label: "For 1 day", minutes: 1440 },
  { label: "Until I unmute" },
]

/** "Alert muted", or until when: the time today, with the day otherwise. The alert's own node says "Muted". */
export function muteLabel(until: string | null, said = "Alert muted", now = new Date()): string {
  if (!until) return said
  const at = new Date(until)
  const day = at.toDateString() === now.toDateString() ? {} : ({ day: "numeric", month: "short" } as const)
  return `${said} until ${at.toLocaleString(undefined, { ...day, hour: "2-digit", minute: "2-digit", hourCycle: "h23" })}`
}
