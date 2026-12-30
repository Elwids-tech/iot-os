import type { AssistantAudience, AssistantDashboardChange, AssistantDashboardProposal, AssistantDetail } from "@iot-os/api-client"
import { PRESET_LABELS } from "../../dashboards/model"
import { dashboardProposals } from "../work"

/* What a draft of a dashboard does, in words (spec 045 US5, ADR-069). */

export type DashboardDraft = Extract<AssistantDashboardProposal, { section: "dashboard_change" }> & {
  changes: AssistantDashboardChange & { audience?: AssistantAudience }
}

export const list = (items: string[]) => new Intl.ListFormat("en", { type: "conjunction" }).format(items)

/** The parts of a panel by the name the server gives them. What is not here is how it looks. */
const parts: Record<string, string> = {
  title: "title",
  description: "description",
  type: "kind of panel",
  readings: "readings",
  devices: "devices",
  links: "links to other dashboards",
  text: "text",
  automation: "automation",
  geofence: "area",
  scale: "scale",
  ranges: "colour ranges",
  color: "colour",
  state_colors: "state colours",
  running_states: "which states count as running",
  state_names: "names of the states",
  order: "order",
  text_size: "text size",
  label: "names",
  decimals: "decimals",
  shorten: "number format",
  range_labels: "limits on the scale",
  alert_limits: "alert limits",
  bucket: "step of the bars",
  period: "period",
  stacked: "whether the counters are stacked",
  columns: "cards in a row",
  show_trails: "trails",
  show_labels: "labels",
  trail_window: "length of the trails",
  layout: "layout",
  preset: "ready-made card",
  rows: "rows",
  compare_limit: "comparison limit",
}

/** "colour ranges and scale", or "" when the server did not say. */
export const partsInWords = (what: string[] | undefined) => (what?.length ? list([...new Set(what.map((one) => parts[one] ?? "look"))]) : "")

const verbs = {
  will: { added: "Add", changed: "Change", removed: "Remove", rename: "Rename", open: "Open", refresh: "Refresh", put: "Put", take: "Take", tag: "Change", move: "Move or resize", show: "Show" },
  did: { added: "Added", changed: "Changed", removed: "Removed", rename: "Renamed", open: "Opens", refresh: "Refreshes", put: "Put", take: "Taken", tag: "Changed", move: "Moved or resized", show: "Shows" },
}

/** Each thing a change does, one line each. */
export function changeInWords(change: AssistantDashboardChange, tense: keyof typeof verbs = "will"): { key: string; text: string }[] {
  const say = verbs[tense]
  const view = change.document?.defaults
  const other: Record<string, string> = {
    period:
      view?.range.mode === "relative"
        ? `${say.open} with ${PRESET_LABELS[view.range.preset].replace("Last", "the last")}`
        : `${say.open} with another period`,
    refresh: view ? (view.refresh ? `${say.refresh} every ${view.refresh} seconds` : `${say.refresh} only when asked`) : `${say.refresh} at another pace`,
    timezone: view ? `${say.show} times ${view.timezone === "utc" ? "in UTC" : "of the browser"}` : `${say.show} times of another zone`,
    folder: change.document ? (change.document.folder ? `${say.put} in ${change.document.folder}` : `${say.take} out of its folder`) : `${say.put} in another folder`,
    tags: `${say.tag} its tags`,
    places: `${say.move} panels`,
  }
  return [
    ...(change.renamed ? [{ key: "name", text: `${say.rename} to ${change.dashboard.name}` }] : []),
    ...change.panels.map((panel) => {
      const what = panel.change === "changed" ? partsInWords(panel.what) : ""
      return { key: `${panel.change} ${panel.id}`, text: `${say[panel.change]} ${panel.title}${what && `: ${what}`}` }
    }),
    ...(change.other ?? []).filter((name) => other[name]).map((name) => ({ key: name, text: other[name] })),
  ]
}

/** Who will see it once it is saved. */
export const audienceInWords = ({ dashboard, audience }: DashboardDraft["changes"], organization: string) =>
  dashboard.uuid === null
    ? "Once saved, only you and people who manage dashboards can open it."
    : !audience || (!audience.everyone && !audience.people.length && !audience.roles.length)
      ? "Only you and people who manage dashboards can open this dashboard."
      : audience.everyone
        ? `Everyone in ${organization} can open this dashboard and will see the change.`
        : `${list([...audience.people, ...audience.roles.map((role) => `everyone with the ${role} role`)])} can open this dashboard and will see the change.`

/** Whether it waits, with the dashboard as it would be. */
export const waits = (proposal: AssistantDashboardProposal): proposal is DashboardDraft =>
  proposal.section === "dashboard_change" && proposal.status === "pending" && !Array.isArray(proposal.changes)

/** The drafts that wait, the latest last. */
export const waitingDrafts = (detail: AssistantDetail | null) => dashboardProposals(detail).filter(waits)
