import { api } from "../lib/api"
import { has, nearest, type Mentionable, type MentionableGroup } from "./mentions"

/* What "@" can name. The person's own directories find it: what they may not see is not offered. */

const kinds: { kind: MentionableGroup["kind"]; label: string; find: (org: string, words: string, limit: number) => Promise<Mentionable[]> }[] = [
  {
    kind: "device",
    label: "Devices",
    find: async (org, search, limit) =>
      (await api.devices(org, { search, lifecycle: "current", per_page: limit })).data.map(({ uuid, name, code, site, entity }) => ({
        kind: "device", uuid, name, detail: entity?.path?.replaceAll("/", " / ") ?? site?.name ?? code,
      })),
  },
  {
    kind: "automation",
    label: "Automations",
    find: async (org, search) => (await api.dashboardWorkflows(org, search, 1, "all")).data.map(({ uuid, name }) => ({ kind: "automation", uuid, name })),
  },
  {
    kind: "dashboard",
    label: "Dashboards",
    find: async (org, search) => (await api.dashboards(org)).filter(({ name }) => has(name, search)).map(({ uuid, name, folder }) => ({ kind: "dashboard", uuid, name, detail: folder ?? undefined })),
  },
  {
    kind: "report",
    label: "Reports",
    find: async (org, search, limit) =>
      (await api.reports(org, { search, per_page: limit })).data.map(({ uuid, title, author }) => ({ kind: "report", uuid, name: title, detail: author?.name })),
  },
  {
    kind: "entity",
    label: "Places",
    find: async (org, search) =>
      (search ? await api.searchEntities(org, search) : await api.entities(org)).data.map(({ uuid, name, type, path }) => ({
        // Two plants have a "Line 1": what it is in tells them apart.
        kind: "entity", uuid, name, detail: path?.split("/").slice(0, -1).join(" / ") || type?.name,
      })),
  },
  {
    kind: "profile",
    label: "Device profiles",
    find: async (org, search, limit) => (await api.deviceProfiles(org, { search, perPage: limit })).data.map(({ uuid, name }) => ({ kind: "profile", uuid, name })),
  },
  {
    kind: "adapter",
    label: "Data sources",
    find: async (org, search) => (await api.deviceAdapters(org)).data.filter(({ name }) => has(name, search)).map(({ uuid, name }) => ({ kind: "adapter", uuid, name })),
  },
  {
    kind: "gateway",
    label: "Gateways",
    find: async (org, search, limit) =>
      // One that publishes for a data source is seen as that data source.
      (await api.gateways(org, { search, per_page: limit })).filter((gateway) => !gateway.adapter).map(({ uuid, name }) => ({ kind: "gateway", uuid, name })),
  },
]

/** "auto" finds the automations too, whatever their names are. */
const namesKind = (label: string, search: string) => search.trim().length > 2 && label.toLowerCase().split(" ").some((word) => word.startsWith(search.trim().toLowerCase()))

/** What can be named that matches, of every kind the person may see. */
export async function mentionable(org: string, search: string): Promise<MentionableGroup[]> {
  const words = search.trim()
  const limit = words ? 6 : 3
  const found = await Promise.allSettled(kinds.map((kind) => kind.find(org, namesKind(kind.label, words) ? "" : words, 10)))
  return nearest(
    found.map((one, at) => ({ kind: kinds[at].kind, label: kinds[at].label, things: one.status === "fulfilled" ? one.value : [] })),
    words,
    limit,
  )
}
