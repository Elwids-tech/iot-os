import { createContext, useContext, useEffect, useId } from "react"
import type { AssistantKeptPageContext, AssistantNamedThing, AssistantPageContext } from "@iot-os/api-client"

/*
 * What the open page tells the assistant (spec 045, FR-009 to FR-012): the item open on it,
 * what is ticked, and the period and filters in use. Never what is typed into a form. The
 * person sees it in words above the message box, where each part can be left out. The server
 * looks every item up again with the person's permissions.
 */

export type PageView = {
  item?: AssistantNamedThing | null
  selected?: AssistantNamedThing[]
  /** `label` says the period in words. */
  range?: { from?: string; to?: string; preset?: string; label: string } | null
  /** A filter's name and its value, both as the page shows them. */
  filters?: Record<string, string>
  /** An open dashboard has changes that are not saved. */
  editing?: boolean
}

const SELECTED_LIMIT = 20
export const MENTION_LIMIT = 10

const kinds: Record<AssistantNamedThing["kind"], { one: string; many: string }> = {
  device: { one: "Device", many: "devices" },
  gateway: { one: "Gateway", many: "gateways" },
  profile: { one: "Device profile", many: "device profiles" },
  adapter: { one: "Data source", many: "data sources" },
  automation: { one: "Automation", many: "automations" },
  alert: { one: "Alert", many: "alerts" },
  dashboard: { one: "Dashboard", many: "dashboards" },
  entity: { one: "Place", many: "places" },
  report: { one: "Report", many: "reports" },
}
export const kindName = (thing: Pick<AssistantNamedThing, "kind">) => kinds[thing.kind].one

export const thingKey = (thing: Pick<AssistantNamedThing, "kind" | "uuid">) => `${thing.kind}:${thing.uuid}`
export const filterKey = (name: string) => `filter:${name}`
export const RANGE_KEY = "range"

/** A fixed period, for a page whose own words are only "custom". */
export function periodLabel(from: string, to: string, timeZone?: string) {
  const at = (iso: string) =>
    new Date(iso).toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone })
  return `${at(from)} to ${at(to)}${timeZone ? ` ${timeZone}` : ""}`
}

/* ------------------------------------------------------------------ the open page */

export type PageStore = {
  get: () => PageView
  set: (id: string, view: PageView | null) => void
  subscribe: (listener: () => void) => () => void
}

/** Holds what the page says. A part of a page, such as a tab with a period, adds to it. */
export function pageStore(): PageStore {
  const parts = new Map<string, PageView>()
  let view: PageView = {}
  const listeners = new Set<() => void>()
  return {
    get: () => view,
    set: (id, next) => {
      if (next) parts.set(id, next)
      else parts.delete(id)
      const merged: PageView = Object.assign({}, ...parts.values())
      if (JSON.stringify(merged) === JSON.stringify(view)) return
      view = merged
      listeners.forEach((listener) => listener())
    },
    subscribe: (listener) => {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
  }
}

export const PageStoreContext = createContext<PageStore | null>(null)

/** Tells the assistant what this page shows, for as long as it is open. */
export function usePageContext(view: PageView | null) {
  const store = useContext(PageStoreContext)
  const id = useId()
  // As text, so a page that builds it anew on each render changes nothing.
  const text = JSON.stringify(view)
  useEffect(() => store?.set(id, JSON.parse(text) as PageView | null), [store, id, text])
  useEffect(() => () => store?.set(id, null), [store, id])
}

/* ------------------------------------------------------------------ what is sent */

/**
 * What the assistant sees of the page: without what the person left out and, while readings
 * may not go to the AI provider, without the alerts and filters the server keeps back too.
 */
export function visible(view: PageView, { dropped, readings }: { dropped: string[]; readings: boolean }): PageView {
  const open = (thing: AssistantNamedThing) => (readings || thing.kind !== "alert") && !dropped.includes(thingKey(thing))
  const filters = Object.entries(view.filters ?? {}).filter(([name]) => readings && !dropped.includes(filterKey(name)))
  const selected = (view.selected ?? []).filter(open)
  return {
    ...(view.item && open(view.item) && { item: view.item }),
    ...(selected.length > 0 && { selected }),
    ...(view.range && !dropped.includes(RANGE_KEY) && { range: view.range }),
    ...(filters.length > 0 && { filters: Object.fromEntries(filters) }),
    ...(view.editing && { editing: true }),
  }
}

const and = (words: string[]) =>
  words.length < 2 ? words.join("") : `${words.slice(0, -1).join(", ")} and ${words[words.length - 1]}`

/** Two are named and more are counted. */
function things(list: AssistantNamedThing[], total = list.length) {
  if (total <= 2) return and(list.map((thing) => thing.name))
  const [first] = list
  return `${total} ${list.every((thing) => thing.kind === first.kind) ? kinds[first.kind].many : "items"}`
}

/** The same in words, or "" when the page shows nothing of its own. */
export function inWords(view: PageView): string {
  const filters = Object.keys(view.filters ?? {})
  return [
    view.item && view.item.name,
    view.selected?.length && `${things(view.selected)} (ticked)`,
    view.range?.label,
    filters.length > 0 && `filtered by ${and(filters.map((name) => name.toLowerCase()))}`,
    view.editing && "unsaved changes",
  ]
    .filter(Boolean)
    .join(" · ")
}

const cut = (text: string, limit: number) => (text.length > limit ? `${text.slice(0, limit - 1)}…` : text)
const reference = ({ kind, uuid }: AssistantNamedThing) => ({ kind, uuid })

/** What goes with a message: things by UUID only, within the server's limits. */
export function toPageContext(page: string, view: PageView, mentions: AssistantNamedThing[]): AssistantPageContext {
  const filters = Object.entries(view.filters ?? {}).slice(0, 10)
  return {
    page,
    ...(view.item && { item: reference(view.item) }),
    ...(view.selected?.length && {
      selected: view.selected.slice(0, SELECTED_LIMIT).map(reference),
      selected_total: view.selected.length,
    }),
    ...(view.range && { range: { from: view.range.from, to: view.range.to, preset: view.range.preset } }),
    ...(filters.length > 0 && { filters: Object.fromEntries(filters.map(([name, value]) => [name, cut(value, 120)])) }),
    ...(view.editing && { editing: true }),
    ...(mentions.length > 0 && { mentions: mentions.slice(0, MENTION_LIMIT).map(reference) }),
  }
}

/** What a sent message had with it, as it was kept with the reply. */
export function keptInWords(kept: AssistantKeptPageContext | undefined): string {
  if (!kept) return ""
  const selected = kept.selected ?? []
  const named = [...(kept.item ? [kept.item] : []), ...(kept.mentions ?? [])]
  return [
    named.length > 0 && and(named.map((thing) => thing.name)),
    selected.length > 0 && things(selected, Math.max(selected.length, kept.selected_total ?? 0)),
  ]
    .filter(Boolean)
    .join(" · ")
}
