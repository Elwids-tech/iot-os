import type { AssistantNamedThing } from "@iot-os/api-client"
import { MENTION_LIMIT, thingKey } from "./pageContext"

/*
 * Naming a device, an automation or anything else with "@" in the message (spec 045,
 * FR-011). The name stands in the text and the thing itself goes with the message, so two
 * of the same name are told apart. Only what is really there is a tag: any other "@" is text.
 */

/** Something named in the text, and where its "@" stands. */
export type Tag = AssistantNamedThing & { at: number }

const opens = (text: string, at: number) => at === 0 || /[\s([{"'“,;:/]/.test(text[at - 1])
const ends = (text: string, at: number) => at >= text.length || !/[\p{L}\p{N}_]/u.test(text[at])
export const endOf = (tag: Tag) => tag.at + tag.name.length + 1
const stands = (text: string, tag: Tag) => text.slice(tag.at, endOf(tag)) === `@${tag.name}` && opens(text, tag.at) && ends(text, endOf(tag))

/** The tags whose name still stands where they are, in the order of the text. */
export const tagsIn = (text: string, tags: Tag[]) => tags.filter((tag) => stands(text, tag)).sort((a, b) => a.at - b.at)

/** Each thing once, for the message. */
export const thingsOf = (tags: Tag[]): AssistantNamedThing[] =>
  tags.filter((tag, at) => tags.findIndex((one) => thingKey(one) === thingKey(tag)) === at).map(({ kind, uuid, name }) => ({ kind, uuid, name }))

/** The tags after a change to the text that left the caret at `caret`. One that was changed is none any more. */
export function follow(tags: Tag[], before: string, after: string, caret: number): Tag[] {
  let kept = after.length - caret
  if (!before.endsWith(after.slice(caret))) {
    kept = 0
    while (kept < Math.min(before.length, after.length) && before[before.length - 1 - kept] === after[after.length - 1 - kept]) kept++
  }
  let same = 0
  while (same < Math.min(before.length, after.length) - kept && before[same] === after[same]) same++
  const moved = tagsIn(before, tags).flatMap((tag) => {
    if (endOf(tag) <= same) return [tag]
    return tag.at >= before.length - kept ? [{ ...tag, at: tag.at + after.length - before.length }] : []
  })
  return tagsIn(after, moved)
}

/** Where these things are named in a text that says only their names, as a sent message does. */
export function standing(text: string, things: AssistantNamedThing[]): Tag[] {
  const found: Tag[] = []
  for (let at = text.indexOf("@"); at >= 0; at = text.indexOf("@", at + 1)) {
    const here = things.filter((thing) => stands(text, { ...thing, at })).sort((a, b) => b.name.length - a.name.length)
    const named = here.filter(({ name }) => name === here[0].name)
    // Of two with one name, the first named is the first sent.
    const thing = named.find((one) => !found.some((tag) => thingKey(tag) === thingKey(one))) ?? (named.length === 1 ? named[0] : undefined)
    if (thing) found.push({ kind: thing.kind, uuid: thing.uuid, name: thing.name, at })
  }
  return found
}

/** An "@" with words behind it that is no tag, and the words to look for it by. */
export type Loose = { at: number; rest: string; words: string[] }
const punctuation = /[.,;:!?)\]}"'”]+$/
export const plain = (typed: string) => typed.trim().replace(punctuation, "")

/** What was written by hand or pasted, and may name something. */
export function looseIn(text: string, tags: Tag[]): Loose[] {
  const found: Loose[] = []
  for (let at = text.indexOf("@"); at >= 0; at = text.indexOf("@", at + 1)) {
    const rest = text.slice(at + 1, at + 1 + LONGEST).split("\n")[0]
    if (!opens(text, at) || !/^\S/.test(rest) || tags.some((tag) => tag.at === at)) continue
    const parts = rest.split(/\s+/)
    const words = [1, 2, 3].filter((count) => count <= parts.length).map((count) => plain(parts.slice(0, count).join(" ")))
    found.push({ at, rest, words: words.filter((word, i) => word.length > 1 && words.indexOf(word) === i) })
  }
  return found.filter(({ words }) => words.length > 0).slice(0, 3)
}

/** The one thing with the longest name that stands at the "@". None when two have that name. */
export function named({ rest }: Loose, things: AssistantNamedThing[]): AssistantNamedThing | null {
  const here = things
    .filter(({ name }) => rest.slice(0, name.length).toLowerCase() === name.toLowerCase() && ends(rest, name.length))
    .sort((a, b) => b.name.length - a.name.length)
  const longest = here.filter(({ name }) => name.length === here[0].name.length)
  return new Set(longest.map(thingKey)).size === 1 ? longest[0] : null
}

/** The longest that is still taken as a name after "@". */
const LONGEST = 60

/** The "@" the caret stands behind, and what is typed after it. */
export function mentionAt(text: string, caret: number, tags: Tag[] = []): { start: number; query: string } | null {
  const start = text.lastIndexOf("@", caret - 1)
  if (start < 0 || caret <= start) return null
  // An address such as someone@example.com is none.
  if (!opens(text, start)) return null
  const query = text.slice(start + 1, caret)
  if (query.length > LONGEST || /^\s|\n/.test(query)) return null
  // Behind a name that was chosen the message goes on.
  if (tags.some((tag) => tag.at === start)) return null
  return { start, query }
}

/** The text with the name in place of what was typed, and where the caret goes. */
export function withName(text: string, start: number, caret: number, name: string) {
  const after = text.slice(caret)
  const before = `${text.slice(0, start)}@${name}`
  return { text: `${before}${/^\s/.test(after) ? "" : " "}${after}`, caret: before.length + 1 }
}

export const mayMention = (tags: Tag[]) => thingsOf(tags).length < MENTION_LIMIT

/* ------------------------------------------------------------ what there is */

export type Mentionable = AssistantNamedThing & { detail?: string }
type Kind = "device" | "automation" | "dashboard" | "entity" | "profile" | "gateway" | "adapter" | "report"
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

/** While the next ones are looked up: of those there are, what still matches. */
export const offered = (groups: MentionableGroup[], search: string, stale: boolean) =>
  groups.map((group) => ({ ...group, things: group.things.filter((thing) => !stale || has(thing.name, search)) })).filter((group) => group.things.length > 0)
