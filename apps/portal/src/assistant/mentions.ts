import type { AssistantNamedThing } from "@iot-os/api-client"
import { MENTION_LIMIT, thingKey } from "./pageContext"

/*
 * Naming a device, an automation or anything else with "@" in the message (spec 045,
 * FR-011). The name stands in the text and the thing itself goes with the message, so two
 * of the same name are told apart.
 */

/** The longest that is still taken as a name after "@". */
const LONGEST = 60

/** The "@" the caret stands behind, and what is typed after it. */
export function mentionAt(text: string, caret: number, named: Pick<AssistantNamedThing, "name">[] = []): { start: number; query: string } | null {
  const start = text.lastIndexOf("@", caret - 1)
  if (start < 0 || caret <= start) return null
  // An address such as someone@example.com is none.
  if (start > 0 && !/[\s([{"'“,;:/]/.test(text[start - 1])) return null
  const query = text.slice(start + 1, caret)
  if (query.length > LONGEST || /^\s|\n/.test(query)) return null
  // Behind a name that was chosen the message goes on.
  if (named.some(({ name }) => query.toLowerCase().startsWith(name.toLowerCase()))) return null
  return { start, query }
}

/** The text with the name in place of what was typed, and where the caret goes. */
export function withName(text: string, start: number, caret: number, name: string) {
  const after = text.slice(caret)
  const before = `${text.slice(0, start)}@${name}`
  return { text: `${before}${/^\s/.test(after) ? "" : " "}${after}`, caret: before.length + 1 }
}

/** Without the things whose name was in the text and is not any more. */
export const stillNamed = <T extends Pick<AssistantNamedThing, "name">>(mentions: T[], before: string, after: string) =>
  mentions.filter(({ name }) => !before.includes(`@${name}`) || after.includes(`@${name}`))

/** The text without the "@" before a name, when the thing no longer goes with it. */
export const withoutMark = (text: string, name: string) => text.replaceAll(`@${name}`, name)

export const mayMention = (mentions: unknown[]) => mentions.length < MENTION_LIMIT

/* ------------------------------------------------------------ what there is */

export type Mentionable = AssistantNamedThing & { detail?: string }
type Kind = "device" | "automation" | "dashboard" | "entity" | "profile" | "gateway" | "adapter"
export type MentionableGroup = { kind: Kind; label: string; things: Mentionable[] }

const wordsOf = (text: string) => text.toLowerCase().split(/\s+/).filter(Boolean)
/** Whether every word typed is in the name. */
export const has = (name: string, search: string) => wordsOf(search).every((word) => name.toLowerCase().includes(word))

/** 0 when the name begins with what was typed, 1 when a word of it does, else 2. */
const distance = (name: string, search: string) => {
  const [text, typed] = [name.toLowerCase(), search.trim().toLowerCase()]
  return text.startsWith(typed) ? 0 : text.includes(` ${typed}`) ? 1 : 2
}

/** The groups with the nearest name first, each thing in the order of its nearness. */
export function nearest(groups: MentionableGroup[], search: string, limit: number): MentionableGroup[] {
  const ordered = groups
    .filter((group) => group.things.length > 0)
    .map((group) => ({ ...group, things: [...group.things].sort((a, b) => distance(a.name, search) - distance(b.name, search)).slice(0, limit) }))
  return search.trim() ? ordered.sort((a, b) => distance(a.things[0].name, search) - distance(b.things[0].name, search)) : ordered
}

/** While the next ones are looked up: of those there are, what still matches and is not named yet. */
export const offered = (groups: MentionableGroup[], search: string, stale: boolean, mentions: AssistantNamedThing[]) => {
  const taken = mentions.map(thingKey)
  return groups
    .map((group) => ({ ...group, things: group.things.filter((thing) => !taken.includes(thingKey(thing)) && (!stale || has(thing.name, search))) }))
    .filter((group) => group.things.length > 0)
}
